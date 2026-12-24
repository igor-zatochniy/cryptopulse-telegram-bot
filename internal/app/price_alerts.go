package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	notificationPriceAlert = "price_alert"
	maxActivePriceAlerts   = 10
	priceAlertBatchLimit   = 100
)

var alertPercentPattern = regexp.MustCompile(`^[+-]?[0-9]{1,4}([.,][0-9]{1,2})?%?$`)

// Обидві часові межі походять із PostgreSQL, незалежно від годинника replica.
type priceObservation struct {
	StartedAt time.Time
	StoredAt  time.Time
}

type priceAlert struct {
	ID       int64
	ChatID   int64
	Symbol   string
	Lang     string
	Percent  float64
	Base     float64
	BaseAt   time.Time
	Target   float64
	Status   string
	Delivery string
}

type priceAlertCrossing struct {
	alert priceAlert
	price float64
	at    time.Time
}

func alertSymbol(raw string) (string, bool) {
	symbol := strings.ToUpper(raw)
	if !strings.HasSuffix(symbol, "USDT") {
		symbol += "USDT"
	}
	switch symbol {
	case "BTCUSDT", "ETHUSDT", "SOLUSDT", "BNBUSDT":
		return symbol, true
	default:
		return "", false
	}
}

func parseAlertPercent(raw string) (float64, error) {
	if !alertPercentPattern.MatchString(raw) {
		return 0, errors.New("invalid percentage format")
	}
	value, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSuffix(raw, "%"), ",", "."), 64)
	if err != nil || value == 0 || value < -99.99 || value > 1000 {
		return 0, errors.New("percentage outside supported range")
	}
	return value, nil
}

func alertTarget(base, percent float64) (float64, error) {
	if !isValidMarketPrice(base) || math.IsNaN(percent) || math.IsInf(percent, 0) ||
		percent == 0 || percent < -99.99 || percent > 1000 {
		return 0, errors.New("invalid alert price or percentage")
	}
	// Множення перед діленням не додає похибку від попереднього округлення 1 + X/100.
	target := base * (10000 + math.Round(percent*100)) / 10000
	if !isValidMarketPrice(target) || (percent > 0 && target <= base) || (percent < 0 && target >= base) {
		return 0, errors.New("invalid alert target")
	}
	return target, nil
}

func (a *App) createPriceAlert(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, symbol string, percent float64) (priceAlert, string, error) {
	entry, ok := a.priceCache.Load(symbol)
	if !ok || entry.UpdatedAt.IsZero() {
		return priceAlert{}, "stale", nil
	}
	target, err := alertTarget(entry.Current, percent)
	if err != nil {
		return priceAlert{}, "invalid", nil
	}

	// Inbox утримує chat lock: перевірка ліміту й INSERT серіалізовані між replicas.
	var count int
	var databaseNow time.Time
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), clock_timestamp() FROM price_alerts AS pa
		WHERE pa.chat_id = $1 AND (pa.status = 'active' OR EXISTS (
			SELECT 1 FROM notification_jobs WHERE price_alert_id = pa.id AND status IN ('pending', 'sending')
		))`, chatID).Scan(&count, &databaseNow); err != nil {
		return priceAlert{}, "", err
	}
	if entry.UpdatedAt.After(databaseNow) || priceAge(databaseNow, entry.UpdatedAt) > priceFreshnessLimit {
		return priceAlert{}, "stale", nil
	}
	if count >= maxActivePriceAlerts {
		return priceAlert{}, "limit", nil
	}
	alert := priceAlert{ChatID: chatID, Symbol: symbol, Lang: lang, Percent: percent, Base: entry.Current, BaseAt: entry.UpdatedAt, Target: target}
	err = db.QueryRowContext(ctx, `INSERT INTO price_alerts
		(chat_id, source_update_id, symbol, language_code, change_percent, base_price, base_price_at, target_price, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, clock_timestamp())
		ON CONFLICT DO NOTHING RETURNING id`, chatID, updateID, symbol, lang, percent, entry.Current, entry.UpdatedAt, target).Scan(&alert.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return priceAlert{}, "duplicate", nil
	}
	return alert, "", err
}

func (a *App) listPriceAlerts(ctx context.Context, db databaseExecutor, chatID int64) ([]priceAlert, error) {
	rows, err := db.QueryContext(ctx, `SELECT pa.id, pa.symbol, pa.change_percent, pa.base_price,
		pa.target_price, pa.status, COALESCE(nj.status, '')
		FROM price_alerts AS pa LEFT JOIN notification_jobs AS nj ON nj.price_alert_id = pa.id
		WHERE pa.chat_id = $1 ORDER BY
		(pa.status = 'active' OR nj.status IN ('pending', 'sending')) DESC NULLS LAST, pa.id DESC LIMIT 20`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var alerts []priceAlert
	for rows.Next() {
		var alert priceAlert
		if err := rows.Scan(&alert.ID, &alert.Symbol, &alert.Percent, &alert.Base, &alert.Target, &alert.Status, &alert.Delivery); err != nil {
			return nil, err
		}
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

func (a *App) cancelPriceAlert(ctx context.Context, db databaseExecutor, chatID, id int64) (bool, error) {
	// Той самий chat lock утримує sender; вже відправлене повідомлення не відкликаємо.
	result, err := db.ExecContext(ctx, `UPDATE price_alerts AS pa SET status = 'canceled', updated_at = NOW()
		WHERE pa.id = $1 AND pa.chat_id = $2 AND (pa.status = 'active' OR EXISTS (
			SELECT 1 FROM notification_jobs WHERE price_alert_id = pa.id AND status IN ('pending', 'sending')
		))`, id, chatID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	_, err = db.ExecContext(ctx, `UPDATE notification_jobs SET status = 'canceled', canceled_at = NOW(),
		claim_token = NULL, claimed_until = NULL, updated_at = NOW(), last_error = 'price alert canceled'
		WHERE price_alert_id = $1 AND chat_id = $2 AND kind = 'price_alert' AND status IN ('pending', 'sending')`, id, chatID)
	return err == nil, err
}

func (a *App) notificationEnabled(ctx context.Context, job NotificationJob) (bool, error) {
	if job.Kind != notificationPriceAlert {
		return a.isSubscribed(ctx, job.ChatID)
	}
	var enabled bool
	err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM price_alerts
		WHERE id = $1 AND chat_id = $2 AND status = 'triggered')`, job.PriceAlertID, job.ChatID).Scan(&enabled)
	return enabled, err
}

func (a *App) evaluatePriceAlerts(ctx context.Context, symbol string, price float64, observation priceObservation) (int, error) {
	if !a.priceAlertsEnabled {
		return 0, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := capturePriceAlertCrossings(dbCtx, a.db, symbol, price, observation); err != nil {
		return 0, err
	}
	return a.processPriceAlertCrossings(ctx)
}

func capturePriceAlertCrossings(ctx context.Context, db databaseExecutor, symbol string, price float64, observation priceObservation) error {
	if _, ok := alertSymbol(symbol); !ok {
		return nil
	}
	if !isValidMarketPrice(price) || observation.StartedAt.IsZero() || observation.StoredAt.IsZero() ||
		observation.StoredAt.Before(observation.StartedAt) {
		return errors.New("cannot evaluate alerts with an invalid or stale quote")
	}
	// Не обмежуємо запис перетинів розміром delivery batch і не чекаємо chat lock.
	_, err := db.ExecContext(ctx, `INSERT INTO price_alert_crossings (alert_id, price, observed_at)
		SELECT id, $2, $4 FROM price_alerts WHERE symbol = $1
		AND status = 'active' AND created_at < $3 AND base_price_at <= $3
		AND $3 >= clock_timestamp() - ($5 * INTERVAL '1 second') AND $4 <= clock_timestamp()
		AND ((change_percent > 0 AND target_price <= $2) OR (change_percent < 0 AND target_price >= $2))
		ORDER BY id ON CONFLICT (alert_id) DO NOTHING`, symbol, price,
		observation.StartedAt, observation.StoredAt, priceFreshnessLimit.Seconds())
	return err
}

func (a *App) processPriceAlertCrossings(ctx context.Context) (int, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := a.db.ExecContext(dbCtx, `DELETE FROM price_alert_crossings AS pc
		USING price_alerts AS pa WHERE pa.id = pc.alert_id AND pa.status <> 'active'`); err != nil {
		return 0, err
	}
	created := 0
	var failures error
	var afterID int64
	for {
		rows, err := a.db.QueryContext(dbCtx, `SELECT pa.id, pa.chat_id, pc.price, pc.observed_at
			FROM price_alert_crossings AS pc JOIN price_alerts AS pa ON pa.id = pc.alert_id
			WHERE pa.status = 'active' AND pa.id > $1 ORDER BY pa.id LIMIT $2`, afterID, priceAlertBatchLimit)
		if err != nil {
			return created, err
		}
		var candidates []priceAlertCrossing
		for rows.Next() {
			var candidate priceAlertCrossing
			if err := rows.Scan(&candidate.alert.ID, &candidate.alert.ChatID, &candidate.price, &candidate.at); err != nil {
				_ = rows.Close()
				return created, err
			}
			candidates = append(candidates, candidate)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return created, err
		}
		if len(candidates) == 0 {
			return created, failures
		}
		triggered, err := a.triggerPriceAlertBatch(dbCtx, candidates)
		if err != nil && dbCtx.Err() == nil {
			// Один некоректний алерт не має зупиняти решту пачки.
			slog.Warn("price alert batch failed; processing alerts one by one", "alerts", len(candidates), "error", err)
			triggered, err = a.triggerPriceAlertsSeparately(dbCtx, candidates)
		}
		created += triggered
		if dbCtx.Err() != nil {
			return created, errors.Join(failures, err, dbCtx.Err())
		}
		failures = errors.Join(failures, err)
		// Зайняті chats не блокують наступну пачку; їхні rows залишаються для повтору.
		afterID = candidates[len(candidates)-1].alert.ID
	}
}

// Пачка фіксується однією транзакцією: після timeout її crossings залишаються для наступного циклу.
func (a *App) triggerPriceAlertBatch(ctx context.Context, candidates []priceAlertCrossing) (int, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	ids := make([]int64, len(candidates))
	lockKeys := make([]int64, len(candidates))
	prices := make([]float64, len(candidates))
	observedAt := make([]time.Time, len(candidates))
	for i, candidate := range candidates {
		ids[i] = candidate.alert.ID
		lockKeys[i] = telegramChatAdvisoryLockKey(candidate.alert.ChatID)
		prices[i] = candidate.price
		observedAt[i] = candidate.at
	}

	// Try-lock не чекає, тому пачка не може утворити deadlock. Стан алертів читаємо окремим запитом після lock.
	rows, err := tx.QueryContext(ctx, `SELECT candidate.id
		FROM unnest($1::bigint[], $2::bigint[]) AS candidate(id, lock_key)
		WHERE pg_try_advisory_xact_lock(candidate.lock_key)`, ids, lockKeys)
	if err != nil {
		return 0, err
	}
	lockedIDs := make([]int64, 0, len(candidates))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		lockedIDs = append(lockedIDs, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	if len(lockedIDs) == 0 {
		return 0, nil
	}

	rows, err = tx.QueryContext(ctx, `UPDATE price_alerts SET status = 'triggered', trigger_price = crossing.price,
		triggered_at = crossing.observed_at, updated_at = NOW()
		FROM unnest($1::bigint[], $2::float8[], $3::timestamptz[]) AS crossing(id, price, observed_at)
		WHERE price_alerts.id = crossing.id AND price_alerts.id = ANY($4::bigint[]) AND price_alerts.status = 'active'
		RETURNING price_alerts.id, price_alerts.chat_id, price_alerts.symbol,
		COALESCE((SELECT s.language_code FROM subscribers AS s WHERE s.chat_id = price_alerts.chat_id), price_alerts.language_code),
		price_alerts.change_percent, price_alerts.base_price, price_alerts.base_price_at, price_alerts.target_price,
		crossing.price, crossing.observed_at`, ids, prices, observedAt, lockedIDs)
	if err != nil {
		return 0, err
	}
	var alertIDs, chatIDs []int64
	var languages, texts []string
	var scheduledAt []time.Time
	for rows.Next() {
		var triggered priceAlertCrossing
		alert := &triggered.alert
		if err := rows.Scan(&alert.ID, &alert.ChatID, &alert.Symbol, &alert.Lang, &alert.Percent, &alert.Base,
			&alert.BaseAt, &alert.Target, &triggered.price, &triggered.at); err != nil {
			_ = rows.Close()
			return 0, err
		}
		alertIDs = append(alertIDs, alert.ID)
		chatIDs = append(chatIDs, alert.ChatID)
		languages = append(languages, alert.Lang)
		texts = append(texts, a.priceAlertTriggeredText(*alert, triggered.price, triggered.at))
		scheduledAt = append(scheduledAt, triggered.at)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	if len(alertIDs) == 0 {
		return 0, nil
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO notification_jobs
		(chat_id, language_code, message_text, scheduled_at, next_attempt_at, kind, price_alert_id)
		SELECT job.chat_id, job.language_code, job.message_text, job.scheduled_at, NOW(), 'price_alert', job.price_alert_id
		FROM unnest($1::bigint[], $2::text[], $3::text[], $4::timestamptz[], $5::bigint[])
			AS job(chat_id, language_code, message_text, scheduled_at, price_alert_id)
		ORDER BY job.price_alert_id`,
		chatIDs, languages, texts, scheduledAt, alertIDs); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM price_alert_crossings WHERE alert_id = ANY($1::bigint[])`, alertIDs); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(alertIDs), nil
}

func (a *App) triggerPriceAlertsSeparately(ctx context.Context, candidates []priceAlertCrossing) (int, error) {
	created := 0
	var failures error
	for _, candidate := range candidates {
		triggered, err := a.triggerPriceAlert(ctx, candidate.alert, candidate.price, candidate.at)
		if err != nil {
			if ctx.Err() != nil {
				return created, err
			}
			slog.Error("failed to trigger price alert", "alert_id", candidate.alert.ID, "error", err)
			failures = errors.Join(failures, err)
			continue
		}
		if triggered {
			created++
		}
	}
	return created, failures
}

func (a *App) priceAlertTriggeredText(alert priceAlert, price float64, observedAt time.Time) string {
	return fmt.Sprintf(apptelegram.AlertText(alert.Lang, "triggered_message"),
		strings.TrimSuffix(alert.Symbol, "USDT"), alert.Percent, alert.Base, alert.Target, price,
		observedAt.In(a.kyivLoc).Format("02.01.2006 15:04:05"))
}

// Кожне спрацювання фіксується окремо: timeout не скасовує вже створені jobs.
func (a *App) triggerPriceAlert(ctx context.Context, candidate priceAlert, price float64, fetchedAt time.Time) (bool, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	locked, err := tryTelegramChatTransactionLock(ctx, tx, candidate.ChatID)
	if err != nil || !locked {
		return false, err
	}
	var alert priceAlert
	err = tx.QueryRowContext(ctx, `UPDATE price_alerts SET status = 'triggered', trigger_price = $2,
		triggered_at = $3, updated_at = NOW() WHERE id = $1 AND status = 'active'
		RETURNING id, chat_id, symbol,
		COALESCE((SELECT s.language_code FROM subscribers AS s WHERE s.chat_id = price_alerts.chat_id), language_code),
		change_percent, base_price, base_price_at, target_price`,
		candidate.ID, price, fetchedAt).Scan(&alert.ID, &alert.ChatID, &alert.Symbol, &alert.Lang,
		&alert.Percent, &alert.Base, &alert.BaseAt, &alert.Target)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	text := a.priceAlertTriggeredText(alert, price, fetchedAt)
	if _, err := tx.ExecContext(ctx, `INSERT INTO notification_jobs
		(chat_id, language_code, message_text, scheduled_at, next_attempt_at, kind, price_alert_id)
		VALUES ($1, $2, $3, $4, NOW(), 'price_alert', $5)`,
		alert.ChatID, alert.Lang, text, fetchedAt, alert.ID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM price_alert_crossings WHERE alert_id = $1`, alert.ID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
