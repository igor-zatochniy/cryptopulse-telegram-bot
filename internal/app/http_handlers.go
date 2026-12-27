package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/time/rate"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/httpserver"
	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/storage"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

// --- HTTP-ОБРОБНИКИ ТА MIDDLEWARE ---

// Handler збирає HTTP routes та transport middleware застосунку.
func (a *App) Handler() http.Handler {
	cronLimiter := rate.NewLimiter(rate.Every(30*time.Second), 5)
	webhookLimiter := httpserver.NewClientRateLimiter(rate.Limit(50), 100, 10*time.Minute)
	metricsHandler := promhttp.Handler()

	mux := http.NewServeMux()
	mux.HandleFunc("/live", httpserver.Method(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}))
	mux.HandleFunc("/ready", httpserver.Method(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		if a.isShuttingDown() {
			http.Error(w, "Service Shutting Down", http.StatusServiceUnavailable)
			return
		}

		dbCheckCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := a.db.PingContext(dbCheckCtx); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("readiness_ping", "error").Inc()
			slog.Error("readiness check failed", "error", err)
			http.Error(w, "Database Unreachable", http.StatusServiceUnavailable)
			return
		}
		a.producerMu.Lock()
		defer a.producerMu.Unlock()
		if a.shuttingDown {
			http.Error(w, "Service Shutting Down", http.StatusServiceUnavailable)
			return
		}
		appmetrics.DBOperationsTotal.WithLabelValues("readiness_ping", "success").Inc()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Ready"))
	}))
	mux.HandleFunc("/metrics", httpserver.Method(http.MethodGet, a.metricsAuthMiddleware(func(w http.ResponseWriter, r *http.Request) {
		appmetrics.ObserveDBPool("query", a.db)
		appmetrics.ObserveDBPool("lock", a.lockDatabase())
		metricsHandler.ServeHTTP(w, r)
	})))
	mux.HandleFunc(
		"/cron",
		httpserver.Method(
			http.MethodPost,
			a.cronAuthMiddleware(
				httpserver.GlobalRateLimit(
					cronLimiter,
					a.producerMiddleware(a.handleCron),
				),
			),
		),
	)
	mux.HandleFunc(
		"/webhook",
		httpserver.Method(
			http.MethodPost,
			a.webhookAuthMiddleware(
				httpserver.ClientRateLimit(
					webhookLimiter,
					a.producerMiddleware(a.handleWebhook),
				),
			),
		),
	)
	return mux
}

func (a *App) producerMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Рахуємо активні HTTP producer-и, щоб shutdown дочекався збереження accepted work у PostgreSQL.
		a.producerMu.Lock()
		if a.shuttingDown {
			a.producerMu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("503 Service Unavailable: Server shutting down"))
			return
		}
		a.producerWG.Add(1)
		a.producerMu.Unlock()

		defer a.producerWG.Done()
		next(w, r)
	}
}

func (a *App) stopAcceptingProducers() {
	a.producerMu.Lock()
	a.shuttingDown = true
	a.producerMu.Unlock()
}

func (a *App) isShuttingDown() bool {
	a.producerMu.Lock()
	defer a.producerMu.Unlock()
	return a.shuttingDown
}

func (a *App) waitForProducers(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		a.producerWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func safeSecretCompare(inputToken, expectedSecret string) bool {
	if expectedSecret == "" {
		return false
	}
	// Порівнюємо секрети у сталий час, щоб не відкривати timing side-channel.
	return subtle.ConstantTimeCompare([]byte(inputToken), []byte(expectedSecret)) == 1
}

func bearerToken(r *http.Request) string {
	const prefix = "Bearer "
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, prefix) {
		return ""
	}
	return strings.TrimPrefix(authHeader, prefix)
}

func (a *App) cronAuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !safeSecretCompare(bearerToken(r), a.cronSecret) {
			appmetrics.CronRunsTotal.WithLabelValues("unauthorized").Inc()
			slog.Warn("unauthorized cron request", "remote_ip", r.RemoteAddr)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (a *App) webhookAuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		providedSecret := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
		if !safeSecretCompare(providedSecret, a.webhookSecret) {
			appmetrics.WebhookUpdatesTotal.WithLabelValues("unauthorized").Inc()
			slog.Warn("unauthorized webhook request", "remote_ip", r.RemoteAddr)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (a *App) acquireCronAdvisoryLock(ctx context.Context) (*sql.Conn, bool, error) {
	conn, err := a.lockDatabase().Conn(ctx)
	if err != nil {
		return nil, false, err
	}

	var acquired bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, workers.CronAdvisoryLockKey).Scan(&acquired); err != nil {
		return nil, false, errors.Join(err, storage.DiscardConnection(conn))
	}

	if !acquired {
		_ = conn.Close()
		return nil, false, nil
	}

	return conn, true, nil
}

func releaseCronAdvisoryLock(ctx context.Context, conn *sql.Conn) {
	if conn == nil {
		return
	}

	releaseCtx, cancel := finalizationContext(ctx, 2*time.Second)
	defer cancel()

	if err := storage.ReleaseAdvisoryLock(releaseCtx, conn, workers.CronAdvisoryLockKey); err != nil {
		slog.Error("failed to release cron advisory lock", "error", err)
	}
}

func (a *App) handleCron(w http.ResponseWriter, r *http.Request) {
	slog.Info("valid cron trigger received, creating durable notification jobs")
	createdJobs, acquired, err := a.runCron(r.Context())
	switch {
	case err != nil && createdJobs == 0:
		w.WriteHeader(http.StatusInternalServerError)
	case !acquired:
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte("Cron execution already in progress"))
	case createdJobs == 0:
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("No notification jobs created"))
	default:
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("Cron batch accepted"))
	}
}

// runCron створює заплановані повідомлення. Його викликає POST /cron або startScheduler.
func (a *App) runCron(ctx context.Context) (int, bool, error) {
	lockConn, acquired, err := a.acquireCronAdvisoryLock(ctx)
	if err != nil {
		appmetrics.CronRunsTotal.WithLabelValues("lock_error").Inc()
		slog.Error("failed to acquire cron advisory lock", "error", err)
		return 0, false, err
	}
	if !acquired {
		appmetrics.CronRunsTotal.WithLabelValues("conflict").Inc()
		slog.Warn("prevented overlapping cron job execution across replicas, run discarded")
		return 0, false, nil
	}
	defer releaseCronAdvisoryLock(ctx, lockConn)

	createdJobs, err := a.createDueNotificationJobs(ctx)
	if err != nil {
		appmetrics.CronRunsTotal.WithLabelValues("create_jobs_error").Inc()
		slog.Error("failed to create durable notification jobs", "created", createdJobs, "error", err)
		if createdJobs == 0 {
			return 0, true, err
		}
	}
	if createdJobs == 0 {
		appmetrics.CronRunsTotal.WithLabelValues("no_jobs").Inc()
		return 0, true, nil
	}

	appmetrics.CronClaimedSubscribersTotal.Add(float64(createdJobs))
	appmetrics.CronRunsTotal.WithLabelValues("accepted").Inc()
	slog.Info("cron batch accepted and durably stored", "jobs", createdJobs)
	notify(a.alertSignal)
	return createdJobs, true, nil
}

func (a *App) metricsAuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		var providedToken string
		if strings.HasPrefix(authHeader, "Bearer ") {
			providedToken = authHeader[7:]
		}

		if !safeSecretCompare(providedToken, a.metricsSecret) {
			slog.Warn("unauthorized metrics endpoint access blocked", "remote_ip", r.RemoteAddr)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		next(w, r)
	}
}

func (a *App) handleWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	payload, err := io.ReadAll(r.Body)
	if err != nil {
		appmetrics.WebhookUpdatesTotal.WithLabelValues("bad_request").Inc()
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	if err := a.acceptTelegramUpdate(r.Context(), payload); err != nil {
		if errors.Is(err, errMalformedTelegramUpdate) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
}

var errMalformedTelegramUpdate = errors.New("malformed telegram update")

// acceptTelegramUpdate зберігає update з webhook або getUpdates. Без помилки update вважається прийнятим.
func (a *App) acceptTelegramUpdate(ctx context.Context, payload []byte) error {
	var update tgbotapi.Update
	if err := json.Unmarshal(payload, &update); err != nil || update.UpdateID == 0 {
		appmetrics.WebhookUpdatesTotal.WithLabelValues("bad_request").Inc()
		return errMalformedTelegramUpdate
	}

	if update.InlineQuery != nil {
		a.acceptInlineQuery(ctx, update.InlineQuery)
		appmetrics.WebhookUpdatesTotal.WithLabelValues("inline").Inc()
		return nil
	}
	if !telegramUpdateNeedsProcessing(update) {
		// На повідомлення в групах бот не реагує, тому їхній текст не зберігаємо.
		appmetrics.WebhookUpdatesTotal.WithLabelValues("ignored").Inc()
		return nil
	}

	message := withEditedMessage(update).Message
	album := ""
	if message != nil {
		album = message.MediaGroupID
	}
	if album != "" && a.lastAlbum.Load() == album {
		// Альбом приходить окремими повідомленнями, а відповідь потрібна одна.
		appmetrics.WebhookUpdatesTotal.WithLabelValues("ignored").Inc()
		return nil
	}
	if isPrivateMessage(message) {
		var err error
		if payload, err = storedMessageUpdate(update); err != nil {
			appmetrics.WebhookUpdatesTotal.WithLabelValues("persist_error").Inc()
			slog.Error("failed to encode text request", "update_id", update.UpdateID, "error", err)
			return err
		}
	}

	inserted, err := a.saveTelegramUpdate(ctx, update, payload)
	if err != nil {
		appmetrics.WebhookUpdatesTotal.WithLabelValues("persist_error").Inc()
		slog.Error("failed to persist telegram update", "update_id", update.UpdateID, "error", err)
		return err
	}

	if album != "" {
		a.lastAlbum.Store(album)
	}
	if inserted {
		appmetrics.WebhookUpdatesTotal.WithLabelValues("accepted").Inc()
	} else {
		appmetrics.WebhookUpdatesTotal.WithLabelValues("duplicate").Inc()
	}
	return nil
}
