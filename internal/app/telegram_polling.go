package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const (
	telegramPollTimeout = 50 * time.Second
	schedulerInterval   = time.Minute
)

// contextHTTPClient перериває довгий запит getUpdates під час зупинки процесу.
type contextHTTPClient struct {
	ctx    context.Context
	client *http.Client
}

func (c contextHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return c.client.Do(req.WithContext(c.ctx))
}

// startTelegramPolling забирає updates сам: Telegram тримає запит відкритим і відповідає, щойно людина щось натисне.
func (a *App) startTelegramPolling(ctx context.Context) {
	poller := *a.bot
	poller.Client = contextHTTPClient{ctx: ctx, client: &http.Client{Timeout: telegramPollTimeout + 10*time.Second}}

	// Поки встановлено webhook, getUpdates не працює. Накопичені updates залишаються в Telegram.
	for attempt := 1; ; attempt++ {
		_, err := poller.MakeRequest("deleteWebhook", tgbotapi.Params{"drop_pending_updates": "false"})
		if err == nil {
			break
		}
		if !a.waitAfterPollingError(ctx, attempt, "failed to remove telegram webhook", err) {
			return
		}
	}
	slog.Info("telegram polling started")

	offset := 0
	for attempt := 0; ctx.Err() == nil; {
		next, err := a.pollTelegramUpdates(ctx, &poller, offset)
		offset = next
		if err == nil {
			a.polledAt.Store(time.Now().UnixNano())
			attempt = 0
			continue
		}
		attempt++
		if !a.waitAfterPollingError(ctx, attempt, "telegram polling failed", err) {
			return
		}
	}
}

// pollTelegramUpdates повертає offset після останнього збереженого update: незбережений Telegram віддасть ще раз.
func (a *App) pollTelegramUpdates(ctx context.Context, poller *tgbotapi.BotAPI, offset int) (int, error) {
	params := tgbotapi.Params{
		"timeout":         strconv.Itoa(int(telegramPollTimeout / time.Second)),
		"allowed_updates": `["message","edited_message","callback_query","inline_query"]`,
	}
	params.AddNonZero("offset", offset)
	response, err := poller.MakeRequest("getUpdates", params)
	if err != nil {
		return offset, err
	}

	var updates []json.RawMessage
	if err := json.Unmarshal(response.Result, &updates); err != nil {
		return offset, err
	}
	for _, payload := range updates {
		var update struct {
			ID int `json:"update_id"`
		}
		if err := json.Unmarshal(payload, &update); err != nil {
			return offset, err
		}
		if err := a.acceptTelegramUpdate(ctx, payload); err != nil {
			if !errors.Is(err, errMalformedTelegramUpdate) {
				return offset, err
			}
			// Повторна доставка не виправить update, який неможливо розібрати, а черга стояла б на місці.
			slog.Warn("malformed telegram update skipped", "update_id", update.ID)
		}
		offset = update.ID + 1
	}
	return offset, nil
}

func (a *App) waitAfterPollingError(ctx context.Context, attempt int, message string, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	delay := min(time.Duration(attempt)*time.Second, 15*time.Second)
	var telegramErr *tgbotapi.Error
	if errors.As(err, &telegramErr) && telegramErr.RetryAfter > 0 {
		delay = time.Duration(telegramErr.RetryAfter) * time.Second
	}
	slog.Warn(message, "attempt", attempt, "retry_in", delay, "error", a.safeTelegramError(err))
	select {
	case <-time.After(delay):
		return true
	case <-ctx.Done():
		return false
	}
}

// startScheduler щохвилини робить те саме, що зовнішній виклик POST /cron.
func (a *App) startScheduler(ctx context.Context) {
	for {
		// Перша секунда хвилини: зведення на 09:00 надходить о 09:00.
		next := time.Now().Truncate(schedulerInterval).Add(schedulerInterval + time.Second)
		select {
		case <-time.After(time.Until(next)):
			runCtx, cancel := context.WithTimeout(ctx, schedulerInterval-5*time.Second)
			_, _, _ = a.runCron(runCtx)
			cancel()
		case <-ctx.Done():
			return
		}
	}
}
