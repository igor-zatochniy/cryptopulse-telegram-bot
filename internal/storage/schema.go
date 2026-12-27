package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// VerifySchema перевіряє об'єкти БД, без яких поточна версія сервісу не може працювати коректно.
func VerifySchema(ctx context.Context, db *sql.DB) error {
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var (
		subscribersTable              bool
		marketPricesTable             bool
		notificationJobsTable         bool
		telegramUpdatesTable          bool
		telegramRepliesTable          bool
		deliveryCooldownColumn        bool
		jobClaimTokenColumn           bool
		jobCanceledAtColumn           bool
		updateShardColumn             bool
		marketPriceConstraint         bool
		priceAlertsTable              bool
		priceAlertJobsIndex           bool
		priceAlertCrossingsTable      bool
		priceAlertTargetIndex         bool
		replyCardColumns              bool
		notificationCardColumn        bool
		digestColumns                 bool
		quietNightsColumn             bool
		menuVersionColumn             bool
		sentAlertColumns              bool
		inviteTables                  bool
		telegramMutationVersionsTable bool
		telegramUpdateStreamTable     bool
		updateEpochColumn             bool
	)

	err := db.QueryRowContext(checkCtx, `SELECT
		to_regclass('public.subscribers') IS NOT NULL,
		to_regclass('public.market_prices') IS NOT NULL,
		to_regclass('public.notification_jobs') IS NOT NULL,
		to_regclass('public.telegram_updates') IS NOT NULL,
		to_regclass('public.telegram_replies') IS NOT NULL,
		to_regclass('public.price_alerts') IS NOT NULL,
		to_regclass('public.notification_jobs_one_per_price_alert') IS NOT NULL,
		to_regclass('public.price_alert_crossings') IS NOT NULL,
		to_regclass('public.price_alerts_one_active_target') IS NOT NULL,
		(SELECT COUNT(*) = 2 FROM information_schema.columns WHERE table_schema = 'public'
			AND table_name = 'telegram_replies' AND column_name IN ('card', 'photo_message')),
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public'
			AND table_name = 'notification_jobs' AND column_name = 'card'),
		(SELECT COUNT(*) = 2 FROM information_schema.columns WHERE table_schema = 'public' AND
			(table_name, column_name) IN (('subscribers', 'digest_minute'), ('notification_jobs', 'digest'))),
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public'
			AND table_name = 'subscribers' AND column_name = 'quiet_nights'),
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public'
			AND table_name = 'subscribers' AND column_name = 'menu_version'),
		(SELECT COUNT(*) = 2 FROM information_schema.columns WHERE table_schema = 'public'
			AND table_name = 'notification_jobs' AND column_name IN ('telegram_message_id', 'photo_file_id')),
		to_regclass('public.chat_sources') IS NOT NULL AND to_regclass('public.invite_links') IS NOT NULL,
		to_regclass('public.telegram_mutation_versions') IS NOT NULL,
		to_regclass('public.telegram_update_stream') IS NOT NULL,
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public'
			AND table_name = 'telegram_updates' AND column_name = 'stream_epoch'),
		EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'public'
			AND table_name = 'subscribers'
			AND column_name = 'delivery_suspended_until'
		),
		EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'public'
			AND table_name = 'notification_jobs'
			AND column_name = 'claim_token'
		),
		EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'public'
			AND table_name = 'notification_jobs'
			AND column_name = 'canceled_at'
		),
		EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'public'
			AND table_name = 'telegram_updates'
			AND column_name = 'shard_id'
		),
		EXISTS (
			SELECT 1
			FROM pg_constraint
			WHERE conrelid = 'public.market_prices'::regclass
			AND conname = 'market_prices_price_check'
		)`).Scan(
		&subscribersTable,
		&marketPricesTable,
		&notificationJobsTable,
		&telegramUpdatesTable,
		&telegramRepliesTable,
		&priceAlertsTable,
		&priceAlertJobsIndex,
		&priceAlertCrossingsTable,
		&priceAlertTargetIndex,
		&replyCardColumns,
		&notificationCardColumn,
		&digestColumns,
		&quietNightsColumn,
		&menuVersionColumn,
		&sentAlertColumns,
		&inviteTables,
		&telegramMutationVersionsTable,
		&telegramUpdateStreamTable,
		&updateEpochColumn,
		&deliveryCooldownColumn,
		&jobClaimTokenColumn,
		&jobCanceledAtColumn,
		&updateShardColumn,
		&marketPriceConstraint,
	)
	if err != nil {
		return fmt.Errorf("inspect database schema: %w", err)
	}

	required := []struct {
		name  string
		ready bool
	}{
		{"table subscribers", subscribersTable},
		{"table market_prices", marketPricesTable},
		{"table notification_jobs", notificationJobsTable},
		{"table telegram_updates", telegramUpdatesTable},
		{"table telegram_replies", telegramRepliesTable},
		{"table price_alerts", priceAlertsTable},
		{"table price_alert_crossings", priceAlertCrossingsTable},
		{"index price_alerts_one_active_target", priceAlertTargetIndex},
		{"columns telegram_replies.card and photo_message", replyCardColumns},
		{"column notification_jobs.card", notificationCardColumn},
		{"columns subscribers.digest_minute and notification_jobs.digest", digestColumns},
		{"column subscribers.quiet_nights", quietNightsColumn},
		{"column subscribers.menu_version", menuVersionColumn},
		{"columns notification_jobs.telegram_message_id and photo_file_id", sentAlertColumns},
		{"tables chat_sources and invite_links", inviteTables},
		{"table telegram_mutation_versions", telegramMutationVersionsTable},
		{"table telegram_update_stream", telegramUpdateStreamTable},
		{"column telegram_updates.stream_epoch", updateEpochColumn},
		{"index notification_jobs_one_per_price_alert", priceAlertJobsIndex},
		{"column subscribers.delivery_suspended_until", deliveryCooldownColumn},
		{"column notification_jobs.claim_token", jobClaimTokenColumn},
		{"column notification_jobs.canceled_at", jobCanceledAtColumn},
		{"column telegram_updates.shard_id", updateShardColumn},
		{"constraint market_prices_price_check", marketPriceConstraint},
	}

	var missing []string
	for _, object := range required {
		if !object.ready {
			missing = append(missing, object.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf(
			"missing required database objects after migration: %s",
			strings.Join(missing, ", "),
		)
	}

	return nil
}
