package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

func (a *App) alertWorker(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()

	pollTicker := time.NewTicker(workers.NotificationJobPollInterval)
	defer pollTicker.Stop()

	for {
		job, err := a.claimPendingNotificationJob(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}

			slog.Error("failed to claim pending notification job", "error", err)
			select {
			case <-pollTicker.C:
				continue
			case <-ctx.Done():
				return
			}
		}

		if job != nil {
			a.processNotificationJob(ctx, *job)
			continue
		}

		select {
		case <-a.alertSignal:
		case <-pollTicker.C:
		case <-ctx.Done():
			return
		}
	}
}

func ensureCurrentJobClaimUpdated(result sql.Result, operation string) error {
	affectedRows, err := result.RowsAffected()
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues(operation, "error").Inc()
		return err
	}
	if affectedRows == 0 {
		appmetrics.DBOperationsTotal.WithLabelValues(operation, "stale_claim").Inc()
		return errJobOwnershipLost
	}
	return nil
}

// createDueNotificationJobs обробляє due subscribers пачками, щоб один cron run не обмежувався першою сотнею.
// Кожна пачка фіксується окремо: помилка наступної не скасовує вже створені jobs.
func (a *App) createDueNotificationJobs(ctx context.Context) (int, error) {
	deadline := time.Now().Add(workers.CronRunBudget)
	total := 0
	for batch := 0; batch < workers.CronMaxBatchesPerRun; batch++ {
		created, err := a.createCronNotificationJobs(ctx)
		total += created
		if err != nil || created < workers.CronBatchLimit || !time.Now().Before(deadline) {
			return total, err
		}
	}
	return total, nil
}

func (a *App) createCronNotificationJobs(ctx context.Context) (int, error) {
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dbCancel()

	tx, err := a.db.BeginTx(dbCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
		return 0, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var claimedAt time.Time
	if err := tx.QueryRowContext(dbCtx, `SELECT NOW()`).Scan(&claimedAt); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
		return 0, err
	}

	// Хвилину доби за Києвом рахує Go: назва часового поясу в PostgreSQL залежить від версії tzdata.
	// Зведення без свіжих цін чекає наступного виклику cron. Час порівнюємо за показами годинника: у ніч переведення
	// година з 03:00 повторюється, але зведення приходить один раз.
	clockChangedAt, clockShift := a.kyivClockChange(claimedAt)
	rows, err := tx.QueryContext(dbCtx, `WITH claim_clock AS (
		SELECT NOW() AS claimed_at
	), due AS (
		SELECT s.chat_id,
		       COALESCE(s.language_code, 'ua') AS language_code,
		       s.digest_minute IS NOT NULL AS digest,
		       COALESCE(s.interval_minutes, 60) AS interval_minutes,
		       claim_clock.claimed_at
		FROM subscribers AS s
		CROSS JOIN claim_clock
		WHERE s.is_subscribed = TRUE
		AND CASE WHEN s.digest_minute IS NULL
			THEN date_trunc('minute', COALESCE(s.last_sent, TIMESTAMPTZ 'epoch')) <= date_trunc('minute', claim_clock.claimed_at) - (COALESCE(s.interval_minutes, 60) * INTERVAL '1 minute')
			ELSE $3::boolean AND MOD($2::int - s.digest_minute + 1440, 1440) <= $4::int
				AND date_trunc('minute', s.last_sent) + (CASE WHEN s.last_sent < $5::timestamptz THEN $6::int ELSE 0 END) * INTERVAL '1 second'
					< date_trunc('minute', claim_clock.claimed_at) - MOD($2::int - s.digest_minute + 1440, 1440) * INTERVAL '1 minute'
		END
		AND (s.cron_claimed_until IS NULL OR s.cron_claimed_until < claim_clock.claimed_at)
		AND (s.delivery_suspended_until IS NULL OR s.delivery_suspended_until <= claim_clock.claimed_at)
		AND NOT EXISTS (
			SELECT 1
			FROM notification_jobs AS nj
			WHERE nj.chat_id = s.chat_id
			AND nj.kind = 'scheduled'
			AND nj.status IN ('pending', 'sending')
		)
		ORDER BY s.last_sent ASC NULLS FIRST
		LIMIT $1
		FOR UPDATE OF s SKIP LOCKED
	), claimed AS (
		UPDATE subscribers AS s
		SET cron_claimed_until = due.claimed_at + INTERVAL '15 minute'
		FROM due
		WHERE s.chat_id = due.chat_id
		RETURNING s.chat_id, due.language_code, due.digest, due.interval_minutes, due.claimed_at
	)
	SELECT chat_id, language_code, digest, interval_minutes, claimed_at FROM claimed`,
		workers.CronBatchLimit, a.kyivMinute(claimedAt), a.pricesFresh(time.Now().UTC()), digestCatchUpMinutes, clockChangedAt, clockShift)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
		return 0, err
	}
	defer rows.Close()

	type rowData struct {
		chatID   int64
		lang     string
		digest   bool
		interval int
		at       time.Time
	}

	var dueRows []rowData
	for rows.Next() {
		var r rowData
		if err := rows.Scan(&r.chatID, &r.lang, &r.digest, &r.interval, &r.at); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
			return 0, err
		}
		dueRows = append(dueRows, r)
	}
	if err := rows.Err(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
		return 0, err
	}

	dueChatIDs := make([]int64, 0, len(dueRows))
	for _, due := range dueRows {
		dueChatIDs = append(dueChatIDs, due.chatID)
	}
	alerts, err := a.loadDigestAlerts(dbCtx, tx, dueChatIDs)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
		return 0, err
	}

	chatIDs := make([]int64, 0, len(dueRows))
	languages := make([]string, 0, len(dueRows))
	texts := make([]string, 0, len(dueRows))
	scheduledAt := make([]time.Time, 0, len(dueRows))
	encodedCards := make([]string, 0, len(dueRows))
	digests := make([]bool, 0, len(dueRows))
	for _, due := range dueRows {
		var message screen
		if due.digest {
			message = a.digestScreen(due.lang, alerts[due.chatID], due.at)
		} else {
			message = a.intervalScreen(due.lang, due.interval, alerts[due.chatID], due.at)
		}

		chatIDs = append(chatIDs, due.chatID)
		languages = append(languages, due.lang)
		texts = append(texts, message.text)
		scheduledAt = append(scheduledAt, due.at)
		encodedCards = append(encodedCards, message.card.encode())
		digests = append(digests, due.digest)
	}

	// Один запит на пачку: час транзакції не залежить від кількості одержувачів.
	if len(chatIDs) > 0 {
		if _, err := tx.ExecContext(
			dbCtx,
			`INSERT INTO notification_jobs (
				chat_id,
				language_code,
				message_text,
				scheduled_at,
				status,
				next_attempt_at,
				card,
				digest
			)
			SELECT due.chat_id, due.language_code, due.message_text, due.scheduled_at, 'pending', due.scheduled_at,
			       NULLIF(due.card, '')::jsonb, due.digest
			FROM unnest($1::bigint[], $2::text[], $3::text[], $4::timestamptz[], $5::text[], $6::boolean[])
				AS due(chat_id, language_code, message_text, scheduled_at, card, digest)`,
			chatIDs,
			languages,
			texts,
			scheduledAt,
			encodedCards,
			digests,
		); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "error").Inc()
		return 0, err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("create_notification_jobs", "success").Inc()
	return len(dueRows), nil
}

func (a *App) formatScheduledNotificationTime(scheduledAt time.Time) string {
	return scheduledAt.In(a.kyivLoc).Format("15:04")
}

// noOtherAlertInDelivery: поки одне повідомлення про алерти чату надсилається, решта чекає на нього.
// Воно забере готові алерти із собою, а не дасть обробникам надіслати їх поодинці.
const noOtherAlertInDelivery = `(nj.kind <> 'price_alert' OR NOT EXISTS (
			SELECT 1 FROM notification_jobs AS other WHERE other.chat_id = nj.chat_id AND other.kind = 'price_alert'
			AND other.id <> nj.id AND other.status = 'sending' AND other.claimed_until > NOW()
		))`

func (a *App) claimPendingNotificationJob(ctx context.Context) (*NotificationJob, error) {
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dbCancel()

	tx, err := a.db.BeginTx(dbCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
		return nil, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	rows, err := tx.QueryContext(dbCtx, `SELECT nj.id, nj.chat_id
		FROM notification_jobs AS nj
		WHERE nj.status IN ('pending', 'sending')
		AND nj.next_attempt_at <= NOW()
		AND (
			nj.status = 'pending'
			OR nj.claimed_until IS NULL
			OR nj.claimed_until < NOW()
		)
		AND `+noOtherAlertInDelivery+`
		ORDER BY (nj.kind = 'price_alert') DESC, nj.scheduled_at ASC, nj.id ASC
		LIMIT $1`, workers.OutboxClaimCandidateLimit)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
		return nil, err
	}
	type notificationCandidate struct {
		id     int64
		chatID int64
	}
	candidates := make([]notificationCandidate, 0, workers.OutboxClaimCandidateLimit)
	for rows.Next() {
		var candidate notificationCandidate
		if err := rows.Scan(&candidate.id, &candidate.chatID); err != nil {
			_ = rows.Close()
			appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	if err := rows.Close(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
		return nil, err
	}
	if err := rows.Err(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
		return nil, err
	}

	for _, candidate := range candidates {
		locked, err := tryTelegramChatTransactionLock(dbCtx, tx, candidate.chatID)
		if err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
			return nil, err
		}
		if !locked {
			continue
		}

		var job NotificationJob
		err = tx.QueryRowContext(dbCtx, `UPDATE notification_jobs AS nj
		SET status = 'sending',
		    attempts = nj.attempts + 1,
		    claim_token = gen_random_uuid(),
		    claimed_until = NOW() + $1::interval,
		    updated_at = NOW()
		WHERE nj.id = $2
		AND nj.status IN ('pending', 'sending')
		AND nj.next_attempt_at <= NOW()
		AND (
			nj.status = 'pending'
			OR nj.claimed_until IS NULL
			OR nj.claimed_until < NOW()
		)
		AND `+noOtherAlertInDelivery+`
		RETURNING nj.id, nj.chat_id, nj.language_code, nj.message_text, nj.claim_token::text, nj.scheduled_at, nj.attempts,
		          nj.kind, COALESCE(nj.price_alert_id, 0), COALESCE(nj.card::text, ''), nj.digest
	`, workers.PostgresInterval(workers.NotificationJobClaimWindow), candidate.id).Scan(
			&job.ID,
			&job.ChatID,
			&job.Lang,
			&job.Text,
			&job.ClaimToken,
			&job.ScheduledAt,
			&job.Attempts,
			&job.Kind,
			&job.PriceAlertID,
			&job.Card,
			&job.Digest,
		)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
			return nil, err
		}

		if err := tx.Commit(); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "error").Inc()
			return nil, err
		}

		appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "success").Inc()
		return &job, nil
	}

	appmetrics.DBOperationsTotal.WithLabelValues("claim_notification_job", "no_claimable_candidate").Inc()
	return nil, nil
}

func (a *App) processNotificationJob(ctx context.Context, job NotificationJob) {
	if processingErr := ctx.Err(); processingErr != nil {
		if markErr := a.markNotificationJobRetry(ctx, job, processingErr); markErr != nil {
			slog.Error("failed to defer canceled notification job", "job_id", job.ID, "error", markErr)
		}
		return
	}

	lockCtx, lockCancel := context.WithTimeout(ctx, 10*time.Second)
	lockConn, lockKey, err := a.acquireTelegramChatAdvisoryLock(lockCtx, job.ChatID)
	lockCancel()
	if err != nil {
		a.deferNotificationJob(ctx, job, fmt.Errorf("acquire telegram chat lock: %w", err))
		return
	}
	defer releaseTelegramChatAdvisoryLock(ctx, lockConn, lockKey)

	subscriptionCtx, subscriptionCancel := context.WithTimeout(
		ctx,
		workers.NotificationSubscriptionCheckTimeout,
	)
	subscribed, err := a.notificationEnabled(subscriptionCtx, job)
	subscriptionCancel()
	if err != nil {
		a.deferNotificationJob(ctx, job, fmt.Errorf("check subscription before delivery: %w", err))
		return
	}
	if !subscribed {
		if err := a.markNotificationJobCanceled(ctx, job); err != nil {
			if errors.Is(err, errJobOwnershipLost) {
				slog.Info("notification job was canceled before delivery", "job_id", job.ID)
			} else {
				slog.Error("failed to persist canceled notification job", "job_id", job.ID, "error", err)
			}
		}
		observeNotificationDelivery(job, "canceled")
		return
	}

	settingsCtx, settingsCancel := context.WithTimeout(ctx, workers.NotificationSubscriptionCheckTimeout)
	silent := a.silentDelivery(settingsCtx, job, time.Now())
	settingsCancel()

	claimCtx, claimCancel := context.WithTimeout(ctx, workers.NotificationClaimValidationTimeout)
	err = a.ensureNotificationJobClaimCurrent(claimCtx, job)
	claimCancel()
	if err != nil {
		if errors.Is(err, errJobOwnershipLost) {
			slog.Warn("skipped notification send for stale claim", "job_id", job.ID, "attempts", job.Attempts)
			observeNotificationDelivery(job, "skipped_stale_claim")
			return
		}
		a.deferNotificationJob(ctx, job, fmt.Errorf("validate notification claim before delivery: %w", err))
		return
	}

	outgoing, keyboard := job, apptelegram.DigestKeyboard(job.Lang, a.priceAlertsEnabled)
	var burst alertBurst
	if job.Kind == notificationPriceAlert {
		if burst = a.collectAlertBurst(ctx, job); len(burst.alerts) > 0 {
			message := a.burstMessage(job.Lang, burst.alerts)
			outgoing.Text, outgoing.Card, keyboard = message.text, message.card.encode(), message.keyboard
		} else {
			keyboard = a.triggeredAlertKeyboard(ctx, job)
		}
	}
	jobs := append([]NotificationJob{job}, burst.jobs...)

	sent, err := a.sendNotification(outgoing, keyboard, silent)
	if err != nil {
		if newChatID, migrated := migratedTelegramChatID(err, job.ChatID); migrated &&
			a.followMigratedTelegramChat(ctx, job.ChatID, newChatID) {
			observeNotificationDelivery(job, "chat_migrated")
			return
		}
		for _, failed := range jobs {
			a.recordNotificationFailure(ctx, failed, err)
		}
		return
	}
	photo := sentPhotoID(sent)
	if len(burst.alerts) > 0 {
		photo = sql.NullString{} // Спільну картку не пересилають: кнопка є лише під окремим алертом.
	}
	for _, delivered := range jobs {
		a.recordNotificationSent(ctx, delivered, sent.MessageID, photo)
	}
	if burst.replaces > 0 {
		a.replaceAlertMessage(ctx, job.ChatID, burst.replaces, sent.MessageID)
	}
}

func (a *App) recordNotificationFailure(ctx context.Context, job NotificationJob, err error) {
	errorType := "transient"
	safeErr := a.safeTelegramError(err)
	slog.Error("failed to send notification", "kind", job.Kind, "chat_id", job.ChatID, "error", safeErr)

	if apptelegram.IsPermanentSendError(err) {
		errorType = "permanent"
		if markErr := a.markNotificationJobFailed(ctx, job, safeErr, true); markErr != nil {
			if errors.Is(markErr, errJobOwnershipLost) {
				slog.Warn("ignored stale notification failure result", "job_id", job.ID, "attempts", job.Attempts)
			} else {
				slog.Error("failed to persist permanent notification failure", "chat_id", job.ChatID, "error", markErr)
			}
		}
	} else if notificationAttemptsExhausted(job, time.Now().UTC(), err) {
		errorType = "exhausted"
		if markErr := a.markNotificationJobFailed(ctx, job, safeErr, false); markErr != nil {
			if errors.Is(markErr, errJobOwnershipLost) {
				slog.Warn("ignored stale notification failure result", "job_id", job.ID, "attempts", job.Attempts)
			} else {
				slog.Error("failed to persist exhausted notification failure", "chat_id", job.ChatID, "error", markErr)
			}
		}
	} else {
		if markErr := a.retryNotificationJobAfter(ctx, job, err, notificationSendRetryDelay(job, err)); markErr != nil {
			if errors.Is(markErr, errJobOwnershipLost) {
				slog.Warn("ignored stale notification retry result", "job_id", job.ID, "attempts", job.Attempts)
			} else {
				slog.Error("failed to persist notification retry", "chat_id", job.ChatID, "error", markErr)
			}
		}
	}

	appmetrics.TelegramSendErrorsTotal.WithLabelValues(errorType).Inc()
	observeNotificationDelivery(job, "failed_"+errorType)
}

func (a *App) recordNotificationSent(ctx context.Context, job NotificationJob, sentMessageID int, photo sql.NullString) {
	finalizationAttempts, err := defaultSentFinalizationPolicy.finalize(
		ctx,
		"notification",
		job.ID,
		sentMessageID,
		func(finalCtx context.Context) error {
			return a.markNotificationJobSentOnce(finalCtx, job, sentMessageID, photo)
		},
	)
	if err != nil {
		if errors.Is(err, errJobOwnershipLost) {
			slog.Warn("ignored stale notification success result", "job_id", job.ID, "attempts", job.Attempts)
			observeNotificationDelivery(job, "sent_stale_claim")
			return
		}

		slog.Error(
			"Telegram notification delivered but database finalization failed",
			"job_id",
			job.ID,
			"chat_id",
			job.ChatID,
			"telegram_message_id",
			sentMessageID,
			"finalization_attempts",
			finalizationAttempts,
			"error",
			err,
		)
		observeNotificationDelivery(job, "sent_persist_error")
		return
	}

	observeNotificationDelivery(job, "sent")
}

func (a *App) sendNotification(job NotificationJob, keyboard *apptelegram.Keyboard, silent bool) (tgbotapi.Message, error) {
	text := notificationMessageForDelivery(job, time.Now().UTC())
	if card := decodeMessageCard(job.Card); card != nil {
		card.silent = silent
		if card.Caption != "" {
			card.Caption += strings.TrimPrefix(text, job.Text) // Попередження про затримку потрібне й під карткою.
		}
		if sent, handled, err := a.sendCard(job.ChatID, 0, card, text, keyboard); handled {
			return sent, err
		}
	}
	msg := tgbotapi.NewMessage(job.ChatID, text)
	msg.ParseMode = "Markdown"
	msg.DisableNotification = silent
	if keyboard != nil {
		msg.ReplyMarkup = keyboard
	}
	return a.bot.Send(msg)
}

func observeNotificationDelivery(job NotificationJob, status string) {
	if job.Kind == notificationPriceAlert {
		appmetrics.PriceAlertDeliveriesTotal.WithLabelValues(status).Inc()
		return
	}
	appmetrics.CronDeliveriesTotal.WithLabelValues(status).Inc()
}

func notificationMessageForDelivery(job NotificationJob, deliveredAt time.Time) string {
	if job.ScheduledAt.IsZero() || priceAge(deliveredAt, job.ScheduledAt) <= priceFreshnessLimit {
		return job.Text
	}

	return fmt.Sprintf("%s\n\n%s", job.Text, apptelegram.Text(job.Lang, "delay_warning"))
}

func (a *App) ensureNotificationJobClaimCurrent(ctx context.Context, job NotificationJob) error {
	var current bool
	err := a.db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1
			FROM notification_jobs
			WHERE id = $1
			AND status = 'sending'
			AND claim_token = $2::uuid
			AND attempts = $3
			AND claimed_until > NOW() + $4::interval
		)`,
		job.ID,
		job.ClaimToken,
		job.Attempts,
		workers.PostgresInterval(workers.TelegramSendLeaseSafetyWindow),
	).Scan(&current)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("validate_notification_claim", "error").Inc()
		return err
	}
	if !current {
		appmetrics.DBOperationsTotal.WithLabelValues("validate_notification_claim", "stale_claim").Inc()
		return errJobOwnershipLost
	}

	appmetrics.DBOperationsTotal.WithLabelValues("validate_notification_claim", "success").Inc()
	return nil
}

func (a *App) deferNotificationJob(ctx context.Context, job NotificationJob, processingErr error) {
	if notificationAttemptsExhausted(job, time.Now().UTC(), processingErr) {
		if err := a.markNotificationJobFailed(ctx, job, processingErr, false); err != nil {
			if errors.Is(err, errJobOwnershipLost) {
				slog.Warn("ignored stale notification failure result", "job_id", job.ID, "attempts", job.Attempts)
			} else {
				slog.Error("failed to persist notification failure", "job_id", job.ID, "error", err)
			}
		}
		observeNotificationDelivery(job, "failed_exhausted")
		return
	}

	if err := a.markNotificationJobRetry(ctx, job, processingErr); err != nil {
		if errors.Is(err, errJobOwnershipLost) {
			slog.Warn("ignored stale notification retry result", "job_id", job.ID, "attempts", job.Attempts)
		} else {
			slog.Error("failed to persist notification retry", "job_id", job.ID, "error", err)
		}
	}
	observeNotificationDelivery(job, "retry")
}

func (a *App) markNotificationJobSentOnce(ctx context.Context, job NotificationJob, messageID int, photo sql.NullString) error {
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_sent", "error").Inc()
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(
		ctx,
		`UPDATE notification_jobs
		 SET status = 'sent',
		     sent_at = NOW(),
		     claim_token = NULL,
		     claimed_until = NULL,
		     last_error = NULL,
		     telegram_message_id = NULLIF($4::bigint, 0),
		     photo_file_id = $5,
		     updated_at = NOW()
		 WHERE id = $1
		 AND status = 'sending'
		 AND claim_token = $2::uuid
		 AND attempts = $3`,
		job.ID,
		job.ClaimToken,
		job.Attempts,
		messageID,
		photo,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_sent", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "mark_notification_sent"); err != nil {
		return err
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE subscribers
		 SET last_sent = GREATEST(last_sent, date_trunc('minute', $2::timestamptz)),
		     cron_claimed_until = NULL,
		     delivery_suspended_until = NULL
		 WHERE chat_id = $1 AND $3 <> 'price_alert'`,
		job.ChatID,
		job.ScheduledAt,
		job.Kind,
	); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_sent", "error").Inc()
		return err
	}

	if err := tx.Commit(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_sent", "error").Inc()
		return err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_sent", "success").Inc()
	return nil
}

func (a *App) markNotificationJobRetry(ctx context.Context, job NotificationJob, sendErr error) error {
	return a.retryNotificationJobAfter(ctx, job, sendErr, telegramRetryDelay(job.Attempts, sendErr))
}

func (a *App) retryNotificationJobAfter(
	ctx context.Context,
	job NotificationJob,
	sendErr error,
	delay time.Duration,
) error {
	dbCtx, dbCancel := finalizationContext(ctx, 5*time.Second)
	defer dbCancel()
	safeErr := a.safeTelegramError(sendErr)

	tx, err := a.db.BeginTx(dbCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_retry", "error").Inc()
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(
		dbCtx,
		`UPDATE notification_jobs
		 SET status = 'pending',
		     claim_token = NULL,
		     claimed_until = NULL,
		     next_attempt_at = NOW() + $2::interval,
		     last_error = $3,
		     updated_at = NOW()
		 WHERE id = $1
		 AND status = 'sending'
		 AND claim_token = $4::uuid
		 AND attempts = $5`,
		job.ID,
		workers.PostgresInterval(delay),
		workers.TruncateError(safeErr.Error(), 500),
		job.ClaimToken,
		job.Attempts,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_retry", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "mark_notification_retry"); err != nil {
		return err
	}

	// Retry захищає сам outbox job, тому subscriber claim можна звільнити
	// і не блокувати майбутні cron cycles довше, ніж потрібно.
	if _, err := tx.ExecContext(
		dbCtx,
		`UPDATE subscribers
		 SET cron_claimed_until = NULL
		 WHERE chat_id = $1 AND $2 <> 'price_alert'`,
		job.ChatID,
		job.Kind,
	); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_retry", "error").Inc()
		return err
	}

	if err := tx.Commit(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_retry", "error").Inc()
		return err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_retry", "success").Inc()
	return nil
}

func (a *App) markNotificationJobCanceled(ctx context.Context, job NotificationJob) error {
	dbCtx, dbCancel := finalizationContext(ctx, 5*time.Second)
	defer dbCancel()

	tx, err := a.db.BeginTx(dbCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_canceled", "error").Inc()
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(
		dbCtx,
		`UPDATE notification_jobs
		 SET status = 'canceled',
		     canceled_at = NOW(),
		     claim_token = NULL,
		     claimed_until = NULL,
		     last_error = 'notification disabled',
		     updated_at = NOW()
		 WHERE id = $1
		 AND status = 'sending'
		 AND claim_token = $2::uuid
		 AND attempts = $3`,
		job.ID,
		job.ClaimToken,
		job.Attempts,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_canceled", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "mark_notification_canceled"); err != nil {
		return err
	}

	if _, err := tx.ExecContext(
		dbCtx,
		`UPDATE subscribers
		 SET cron_claimed_until = NULL
		 WHERE chat_id = $1 AND $2 <> 'price_alert'`,
		job.ChatID,
		job.Kind,
	); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_canceled", "error").Inc()
		return err
	}

	if err := tx.Commit(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_canceled", "error").Inc()
		return err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_canceled", "success").Inc()
	return nil
}

func (a *App) markNotificationJobFailed(
	ctx context.Context,
	job NotificationJob,
	sendErr error,
	permanent bool,
) error {
	dbCtx, dbCancel := finalizationContext(ctx, 5*time.Second)
	defer dbCancel()
	safeErr := a.safeTelegramError(sendErr)

	tx, err := a.db.BeginTx(dbCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_failed", "error").Inc()
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(
		dbCtx,
		`UPDATE notification_jobs
		 SET status = 'failed',
		     failed_at = NOW(),
		     claim_token = NULL,
		     claimed_until = NULL,
		     last_error = $2,
		     updated_at = NOW()
		 WHERE id = $1
		 AND status = 'sending'
		 AND claim_token = $3::uuid
		 AND attempts = $4`,
		job.ID,
		workers.TruncateError(safeErr.Error(), 500),
		job.ClaimToken,
		job.Attempts,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_failed", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "mark_notification_failed"); err != nil {
		return err
	}

	if permanent {
		if _, err := tx.ExecContext(
			dbCtx,
			`UPDATE subscribers
			 SET is_subscribed = FALSE,
			     cron_claimed_until = NULL,
			     delivery_suspended_until = NULL
			 WHERE chat_id = $1 AND $2 <> 'price_alert'`,
			job.ChatID,
			job.Kind,
		); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_failed", "error").Inc()
			return err
		}
	} else {
		if _, err := tx.ExecContext(
			dbCtx,
			`UPDATE subscribers
			 SET cron_claimed_until = NULL,
			     delivery_suspended_until = NOW() + $2::interval
			 WHERE chat_id = $1 AND $3 <> 'price_alert'`,
			job.ChatID,
			workers.PostgresInterval(workers.NotificationFailureCooldown),
			job.Kind,
		); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_failed", "error").Inc()
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_failed", "error").Inc()
		return err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("mark_notification_failed", "success").Inc()
	return nil
}
