package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	healthSignalInterval = time.Minute
	// Поки стан ще невідомий, його видно за кілька секунд: перший сигнал не чекає цілої хвилини.
	healthStartInterval = 5 * time.Second
	healthSignalTimeout = 10 * time.Second
	healthPingTimeout   = 5 * time.Second
	// Без нових цін або відповідей getUpdates довше за цей час бот не робить своєї роботи, навіть якщо процес живий.
	// Порожня відповідь getUpdates надходить що 50 секунд, а ціни без потоку Binance — що 15.
	healthStaleAfter = 2 * time.Minute
	// Telegram рахується лише в режимі polling: про webhook процес не знає, чи він доходить.
	healthNoDatabase = "база даних не відповідає"
	healthNoTelegram = "бот не отримує повідомлень із Telegram"
)

// startHealthSignal щохвилини повідомляє Site Checker, що бот працює, або називає проблему. Якщо процес зупиниться
// чи зависне, сигнали зникнуть, і тоді про це напише сам Site Checker.
func (a *App) startHealthSignal(ctx context.Context, address string, polling bool) {
	client := &http.Client{Timeout: healthSignalTimeout}
	startedAt := time.Now()
	interval := healthStartInterval
	first, failed, reported := true, false, ""
	for {
		select {
		case <-time.After(interval):
		case <-ctx.Done():
			return
		}
		healthy, problem := a.checkHealth(ctx, startedAt, time.Now(), polling)
		if ctx.Err() != nil {
			return
		}
		if !healthy && problem == "" {
			continue
		}
		interval = healthSignalInterval
		if problem != reported {
			reported = problem
			if problem != "" {
				slog.Error("health check found a problem", "problem", problem)
			} else {
				slog.Info("health check passes again")
			}
		}
		err := sendHealthSignal(ctx, client, address, problem)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !failed:
			slog.Warn("health signal was not accepted", "error", err)
		case err == nil && (first || failed):
			slog.Info("health signal accepted")
			first = false
		}
		failed = err != nil
	}
}

// checkHealth повертає false без проблеми, поки після старту ще не все встигло відповісти: бот, який падає
// одразу після запуску, не має повідомляти, що все гаразд.
func (a *App) checkHealth(ctx context.Context, startedAt, now time.Time, polling bool) (bool, string) {
	pingCtx, cancel := context.WithTimeout(ctx, healthPingTimeout)
	defer cancel()
	if err := a.db.PingContext(pingCtx); err != nil {
		// Без бази ціни й повідомлення теж стоять, тому називаємо лише причину.
		return false, healthNoDatabase
	}

	starting := now.Sub(startedAt) < healthStaleAfter
	healthy := true
	var stale []string
	for _, coin := range trackedCoins {
		entry, ok := a.priceCache.Load(coin.Symbol)
		if !ok || priceAge(now, entry.UpdatedAt) > healthStaleAfter {
			healthy = false
			stale = append(stale, coin.Label)
		}
	}
	var problems []string
	switch len(stale) {
	case 0:
	case len(trackedCoins):
		problems = append(problems, "ціни не оновлюються")
	default:
		problems = append(problems, "не оновлюється ціна "+strings.Join(stale, ", "))
	}
	if polling && now.Sub(time.Unix(0, a.polledAt.Load())) > healthStaleAfter {
		healthy = false
		problems = append(problems, healthNoTelegram)
	}
	if healthy || starting {
		return healthy, ""
	}
	return false, strings.Join(problems, ", ")
}

// sendHealthSignal не показує адресу в помилці: хто її знає, той може надсилати сигнали замість бота.
func sendHealthSignal(ctx context.Context, client *http.Client, address, problem string) error {
	method, body := http.MethodGet, io.Reader(nil)
	if problem != "" {
		method, address, body = http.MethodPost, strings.TrimRight(address, "/")+"/fail", strings.NewReader(problem)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("the address of the signal is not valid")
	}
	if problem != "" {
		request.Header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	response, err := client.Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return urlErr.Err
		}
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("unexpected status %d", response.StatusCode)
	}
	return nil
}
