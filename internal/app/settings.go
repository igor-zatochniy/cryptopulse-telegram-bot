package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// Ніч за Києвом: з 23:00 до 07:00.
const (
	nightStartHour = 23
	nightEndHour   = 7
)

func (a *App) settingsScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string) (screen, error) {
	current, err := a.loadSubscription(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	digest := apptelegram.SettingsText(lang, "digest_off")
	switch {
	case !current.subscribed:
	case current.digestMinute < 0:
		digest = fmt.Sprintf(apptelegram.SettingsText(lang, "digest_often"), apptelegram.FormatInterval(lang, current.interval))
	default:
		digest = fmt.Sprintf(apptelegram.SettingsText(lang, "digest_daily"), apptelegram.FormatDigestMinute(current.digestMinute))
	}
	return screen{
		text:     "*" + apptelegram.SettingsText(lang, "title") + "*\n" + apptelegram.SettingsText(lang, "note"),
		keyboard: apptelegram.SettingsKeyboard(lang, digest, current.quietNights, a.priceAlertsEnabled, chatID > 0),
	}, nil
}

func (a *App) handleSettingsCallback(ctx context.Context, db databaseExecutor, query *tgbotapi.CallbackQuery, lang string) error {
	chatID := query.Message.Chat.ID
	var err error
	switch data := query.Data; {
	case data == apptelegram.SettingsQuietOnCallback, data == apptelegram.SettingsQuietOffCallback:
		err = a.saveChatSetting(ctx, db, chatID, lang, "quiet_nights", data == apptelegram.SettingsQuietOnCallback)
	case strings.HasPrefix(data, apptelegram.SettingsLanguagePrefix):
		if selected := strings.TrimPrefix(data, apptelegram.SettingsLanguagePrefix); apptelegram.AllowedLanguage(selected) {
			lang = selected
			err = a.saveChatSetting(ctx, db, chatID, lang, "language_code", lang)
		}
	}
	var reply screen
	if err == nil {
		reply, err = a.settingsScreen(ctx, db, chatID, lang)
	}
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("update_settings", "error").Inc()
		slog.Error("failed to update chat settings", "chat_id", chatID, "error", err)
		return err
	}
	a.acknowledgeCallback(ctx, query.ID)
	a.replaceScreen(ctx, query.Message, reply)
	return nil
}

// ensureChatSettings створює для чату рядок із вимкненою розсилкою; наявний не змінює.
func ensureChatSettings(ctx context.Context, db databaseExecutor, chatID int64, lang string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO subscribers (chat_id, interval_minutes, last_sent, language_code, is_subscribed, digest_minute)
		VALUES ($1, $3, NOW(), $2, FALSE, $4) ON CONFLICT (chat_id) DO NOTHING`,
		chatID, lang, digestIntervalMinutes, apptelegram.DefaultDigestMinute)
	return err
}

// saveChatSetting змінює одну колонку.
func (a *App) saveChatSetting(ctx context.Context, db databaseExecutor, chatID int64, lang, column string, value any) error {
	var query string
	switch column {
	case "quiet_nights":
		query = `UPDATE subscribers SET quiet_nights = $2 WHERE chat_id = $1`
	case "language_code":
		query = `UPDATE subscribers SET language_code = $2 WHERE chat_id = $1`
	default:
		return fmt.Errorf("unknown chat setting %q", column)
	}
	if err := ensureChatSettings(ctx, db, chatID, lang); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, query, chatID, value)
	return err
}

func (a *App) isNight(at time.Time) bool {
	hour := at.In(a.kyivLoc).Hour()
	return hour >= nightStartHour || hour < nightEndHour
}

// silentDelivery: зведення завжди тихе, решта — вночі, якщо так вибрано. Помилка читання не має глушити алерт.
func (a *App) silentDelivery(ctx context.Context, job NotificationJob, now time.Time) bool {
	if job.Digest || !a.isNight(now) {
		return job.Digest
	}
	var quiet bool
	if err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM subscribers WHERE chat_id = $1 AND quiet_nights)`,
		job.ChatID).Scan(&quiet); err != nil {
		slog.Warn("failed to read night setting; sending with sound", "chat_id", job.ChatID, "error", err)
		return false
	}
	return quiet
}
