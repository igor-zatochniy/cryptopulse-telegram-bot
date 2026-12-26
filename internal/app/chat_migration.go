package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
)

// migratedTelegramChatID повертає новий ID, якщо Telegram відхилив send через перетворення групи на супергрупу.
func migratedTelegramChatID(sendErr error, chatID int64) (int64, bool) {
	var telegramErr *tgbotapi.Error
	if !errors.As(sendErr, &telegramErr) {
		return 0, false
	}
	newChatID := telegramErr.MigrateToChatID
	return newChatID, newChatID != 0 && newChatID != chatID
}

// followMigratedTelegramChat викликається sender-ом, який уже утримує advisory lock старого chat.
func (a *App) followMigratedTelegramChat(ctx context.Context, oldChatID, newChatID int64) bool {
	dbCtx, cancel := finalizationContext(ctx, 5*time.Second)
	defer cancel()

	err := func() error {
		tx, err := a.db.BeginTx(dbCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if err := migrateTelegramChat(dbCtx, tx, oldChatID, newChatID); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("migrate_telegram_chat", "error").Inc()
		slog.Error("failed to migrate Telegram chat", "chat_id", oldChatID, "new_chat_id", newChatID, "error", err)
		return false
	}
	appmetrics.DBOperationsTotal.WithLabelValues("migrate_telegram_chat", "success").Inc()
	slog.Info("Telegram group was upgraded; chat data moved", "chat_id", oldChatID, "new_chat_id", newChatID)
	return true
}

// migrateTelegramChat переносить налаштування, алерти та недоставлені повідомлення на ID супергрупи.
// Caller утримує lock старого chat. Locks беруться лише в порядку старий -> новий, тому цикл очікування неможливий.
// Повторний виклик безпечний: після першого рядків зі старим ID немає.
func migrateTelegramChat(ctx context.Context, tx databaseExecutor, oldChatID, newChatID int64) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, telegramChatAdvisoryLockKey(newChatID)); err != nil {
		return fmt.Errorf("lock new Telegram chat: %w", err)
	}

	for _, step := range []struct{ name, query string }{
		// Якщо в супергрупі вже є налаштування, стара підписка замінює їх лише за доведено новішою командою.
		{"subscriber", `WITH moved AS (
				DELETE FROM subscribers WHERE chat_id = $1
				RETURNING interval_minutes, last_sent, language_code, is_subscribed, digest_minute, quiet_nights
			)
			INSERT INTO subscribers AS current (chat_id, interval_minutes, last_sent, language_code, is_subscribed, digest_minute, quiet_nights)
			SELECT $2::bigint, interval_minutes, last_sent, language_code, is_subscribed, digest_minute, quiet_nights FROM moved
			ON CONFLICT (chat_id) DO UPDATE SET
				interval_minutes = EXCLUDED.interval_minutes,
				digest_minute = EXCLUDED.digest_minute,
				quiet_nights = EXCLUDED.quiet_nights,
				last_sent = GREATEST(current.last_sent, EXCLUDED.last_sent),
				is_subscribed = EXCLUDED.is_subscribed,
				delivery_suspended_until = NULL
			WHERE EXISTS (
				SELECT 1 FROM telegram_mutation_versions AS moved_version
				WHERE moved_version.chat_id = $1 AND moved_version.setting = 'subscription'
				AND NOT EXISTS (
					SELECT 1 FROM telegram_mutation_versions AS current_version
					WHERE current_version.chat_id = $2 AND current_version.setting = 'subscription'
					AND (current_version.stream_epoch, current_version.update_id)
						> (moved_version.stream_epoch, moved_version.update_id)
				)
			)`},
		{"setting versions", `WITH moved AS (
				DELETE FROM telegram_mutation_versions WHERE chat_id = $1
				RETURNING setting, stream_epoch, update_id
			)
			INSERT INTO telegram_mutation_versions AS current (chat_id, setting, stream_epoch, update_id)
			SELECT $2::bigint, setting, stream_epoch, update_id FROM moved
			ON CONFLICT (chat_id, setting) DO UPDATE
			SET stream_epoch = EXCLUDED.stream_epoch, update_id = EXCLUDED.update_id
			WHERE (current.stream_epoch, current.update_id) < (EXCLUDED.stream_epoch, EXCLUDED.update_id)`},
		// Однаковий активний поріг у чаті може бути лише один.
		{"duplicate price alerts", `UPDATE price_alerts AS moved SET status = 'canceled', updated_at = NOW()
			WHERE moved.chat_id = $1 AND moved.status = 'active' AND EXISTS (
				SELECT 1 FROM price_alerts AS current
				WHERE current.chat_id = $2 AND current.status = 'active'
				AND current.symbol = moved.symbol AND current.target_price = moved.target_price
			)`},
		{"price alerts", `UPDATE price_alerts SET chat_id = $2 WHERE chat_id = $1`},
		// last_sent не змінено, тому наступний cron створить планове сповіщення вже для нового ID.
		{"scheduled notification", `UPDATE notification_jobs SET status = 'canceled', canceled_at = NOW(),
				claim_token = NULL, claimed_until = NULL, updated_at = NOW(),
				last_error = 'group upgraded to supergroup ' || $2::bigint
			WHERE chat_id = $1 AND kind = 'scheduled' AND status IN ('pending', 'sending')`},
		// Скидання claim_token робить результат worker-а, що чекає lock старого chat, неактуальним.
		{"price alert notifications", `UPDATE notification_jobs SET chat_id = $2, status = 'pending', attempts = 0,
				claim_token = NULL, claimed_until = NULL, next_attempt_at = NOW(), updated_at = NOW()
			WHERE chat_id = $1 AND kind = 'price_alert' AND status IN ('pending', 'sending')`},
		// Повідомлення старої групи недоступні для редагування за новим ID.
		{"message edits", `UPDATE telegram_replies SET status = 'failed', failed_at = NOW(),
				claim_token = NULL, claimed_until = NULL, updated_at = NOW(),
				last_error = 'group upgraded to supergroup ' || $2::bigint
			WHERE chat_id = $1 AND operation = 'edit_message' AND status IN ('pending', 'sending')`},
		{"replies", `UPDATE telegram_replies SET chat_id = $2, status = 'pending', attempts = 0,
				claim_token = NULL, claimed_until = NULL, next_attempt_at = NOW(), updated_at = NOW()
			WHERE chat_id = $1 AND operation = 'send_message' AND status IN ('pending', 'sending')`},
	} {
		if _, err := tx.ExecContext(ctx, step.query, oldChatID, newChatID); err != nil {
			return fmt.Errorf("move %s to new Telegram chat: %w", step.name, err)
		}
	}
	return nil
}
