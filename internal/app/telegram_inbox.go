package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"strconv"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/storage"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

func telegramUpdateChatID(update tgbotapi.Update) (int64, bool) {
	if update.Message != nil && update.Message.Chat != nil {
		return update.Message.Chat.ID, true
	}
	if update.CallbackQuery != nil && update.CallbackQuery.Message != nil && update.CallbackQuery.Message.Chat != nil {
		return update.CallbackQuery.Message.Chat.ID, true
	}
	if update.EditedMessage != nil && update.EditedMessage.Chat != nil {
		return update.EditedMessage.Chat.ID, true
	}
	if update.ChannelPost != nil && update.ChannelPost.Chat != nil {
		return update.ChannelPost.Chat.ID, true
	}
	if update.EditedChannelPost != nil && update.EditedChannelPost.Chat != nil {
		return update.EditedChannelPost.Chat.ID, true
	}
	return 0, false
}

// telegramUpdateNeedsProcessing має охоплювати всі updates, які обробляє processTelegramUpdateWithDB.
func telegramUpdateNeedsProcessing(update tgbotapi.Update) bool {
	if update.CallbackQuery != nil || isPrivateEdit(update.EditedMessage) {
		return true
	}
	return update.Message != nil && (update.Message.IsCommand() || update.Message.MigrateToChatID != 0 || isPrivateMessage(update.Message))
}

func telegramShardIndex(chatID int64, shardCount int) int {
	if shardCount <= 1 {
		return 0
	}

	idx := chatID % int64(shardCount)
	if idx < 0 {
		idx += int64(shardCount)
	}
	return int(idx)
}

func telegramWorkerShardIDs(workerID int, workerCount int) []int32 {
	if workerCount < 1 || workerID < 0 || workerID >= workerCount {
		return nil
	}

	shardIDs := make([]int32, 0, workers.TelegramUpdateShardCount/workerCount+1)
	for shardID := workerID; shardID < workers.TelegramUpdateShardCount; shardID += workerCount {
		shardIDs = append(shardIDs, int32(shardID))
	}
	return shardIDs
}

func (a *App) saveTelegramUpdate(ctx context.Context, update tgbotapi.Update, payload []byte) (bool, error) {
	chatID, ok := telegramUpdateChatID(update)
	if !ok {
		chatID = 0
	}
	shardID := telegramShardIndex(chatID, workers.TelegramUpdateShardCount)

	inserted, err := a.insertTelegramUpdate(ctx, update, chatID, shardID, payload)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("save_telegram_update", "error").Inc()
		return false, err
	}
	appmetrics.DBOperationsTotal.WithLabelValues("save_telegram_update", "success").Inc()
	if count := len(a.updateSignals); inserted && count > 0 {
		notify(a.updateSignals[shardID%count])
	}
	return inserted, nil
}

func (a *App) insertTelegramUpdate(ctx context.Context, update tgbotapi.Update, chatID int64, shardID int, payload []byte) (bool, error) {
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dbCancel()

	// Звичайний випадок — один запит: кожне звернення до БД іде через мережу, а людина чекає.
	var saved bool
	if err := a.db.QueryRowContext(dbCtx, `WITH saved AS (
			INSERT INTO telegram_updates (update_id, chat_id, shard_id, stream_epoch, payload, status, next_attempt_at)
			SELECT $1, $2, $3, epoch, $4::jsonb, 'pending', NOW() FROM telegram_update_stream
			WHERE singleton AND last_received_at >= clock_timestamp() - INTERVAL '7 days'
			ON CONFLICT (update_id) DO NOTHING
			RETURNING update_id
		), touched AS (
			UPDATE telegram_update_stream SET last_received_at = clock_timestamp()
			WHERE singleton AND last_received_at < clock_timestamp() - INTERVAL '1 hour' AND EXISTS (SELECT 1 FROM saved)
		)
		SELECT EXISTS (SELECT 1 FROM saved)`,
		int64(update.UpdateID), chatID, shardID, string(payload)).Scan(&saved); err != nil || saved {
		return saved, err
	}

	// Повтор від Telegram або перший update після тижня тиші.
	tx, err := a.db.BeginTx(dbCtx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Telegram може почати нову послідовність IDs після тижня без updates.
	var epoch int64
	var epochExpired bool
	if err := tx.QueryRowContext(dbCtx, `SELECT epoch, last_received_at < clock_timestamp() - INTERVAL '7 days'
		FROM telegram_update_stream WHERE singleton = TRUE`).Scan(&epoch, &epochExpired); err != nil {
		return false, err
	}
	if epochExpired {
		// Спільний рядок блокуємо лише для зміни епохи; під lock умову перевіряємо повторно.
		if err := tx.QueryRowContext(dbCtx, `SELECT epoch + CASE
			WHEN last_received_at < clock_timestamp() - INTERVAL '7 days' THEN 1 ELSE 0 END
			FROM telegram_update_stream WHERE singleton = TRUE FOR UPDATE`).Scan(&epoch); err != nil {
			return false, err
		}
	}
	result, err := tx.ExecContext(
		dbCtx,
		`INSERT INTO telegram_updates (
			update_id,
			chat_id,
			shard_id,
			stream_epoch,
			payload,
			status,
			next_attempt_at
		) VALUES ($1, $2, $3, $5, $4::jsonb, 'pending', NOW())
		ON CONFLICT (update_id) DO NOTHING`,
		int64(update.UpdateID),
		chatID,
		shardID,
		string(payload),
		epoch,
	)
	if err != nil {
		return false, err
	}

	inserted, err := result.RowsAffected()
	if err != nil {
		return false, err
	}

	if inserted > 0 {
		// Годинної точності досить для тижневої межі; інакше кожен webhook чекав би один спільний рядок.
		if _, err := tx.ExecContext(dbCtx, `UPDATE telegram_update_stream
			SET epoch = GREATEST(epoch, $1), last_received_at = clock_timestamp()
			WHERE singleton = TRUE AND (epoch < $1 OR last_received_at < clock_timestamp() - INTERVAL '1 hour')`, epoch); err != nil {
			return false, err
		}
	}
	return inserted > 0, tx.Commit()
}

func (a *App) claimPendingTelegramUpdateForWorker(
	ctx context.Context,
	workerID int,
	workerCount int,
) (*TelegramUpdateJob, error) {
	if workerCount < 1 || workerID < 0 || workerID >= workerCount {
		return nil, fmt.Errorf("invalid Telegram worker partition %d/%d", workerID, workerCount)
	}
	shardIDs := telegramWorkerShardIDs(workerID, workerCount)
	if len(shardIDs) == 0 {
		return nil, nil
	}

	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dbCancel()

	var job TelegramUpdateJob
	err := a.db.QueryRowContext(dbCtx, `WITH next_update AS (
		SELECT tu.update_id
		FROM telegram_updates AS tu
		WHERE tu.shard_id = ANY($1::integer[])
		AND tu.status IN ('pending', 'processing')
		AND tu.next_attempt_at <= NOW()
		AND (
			tu.status = 'pending'
			OR tu.claimed_until IS NULL
			OR tu.claimed_until < NOW()
		)
		AND NOT EXISTS (
			SELECT 1
			FROM telegram_updates AS earlier
			WHERE earlier.chat_id = tu.chat_id
			AND earlier.status IN ('pending', 'processing')
				AND (earlier.stream_epoch, earlier.update_id) < (tu.stream_epoch, tu.update_id)
		)
		ORDER BY tu.stream_epoch, tu.update_id ASC
		LIMIT 1
		FOR UPDATE OF tu SKIP LOCKED
	), claimed AS (
		UPDATE telegram_updates AS tu
		SET status = 'processing',
		    attempts = tu.attempts + 1,
		    claimed_until = NOW() + $2::interval,
		    updated_at = NOW()
		FROM next_update
		WHERE tu.update_id = next_update.update_id
		RETURNING tu.update_id, tu.chat_id, tu.payload::text, tu.attempts, tu.stream_epoch
	)
	SELECT update_id, chat_id, payload, attempts, stream_epoch FROM claimed`,
		shardIDs,
		workers.PostgresInterval(workers.TelegramUpdateClaimWindow),
	).Scan(
		&job.UpdateID,
		&job.ChatID,
		&job.Payload,
		&job.Attempts,
		&job.StreamEpoch,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("claim_telegram_update", "error").Inc()
		return nil, err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("claim_telegram_update", "success").Inc()
	return &job, nil
}

func newSignals(count int) []chan struct{} {
	signals := make([]chan struct{}, count)
	for i := range signals {
		signals[i] = make(chan struct{}, 1)
	}
	return signals
}

// notify не блокує: один непрочитаний сигнал уже змусить обробника перевірити чергу.
func notify(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}

func (a *App) updateWorkerPartition(
	ctx context.Context,
	wg *sync.WaitGroup,
	workerID int,
	workerCount int,
) {
	defer wg.Done()

	var received chan struct{}
	if workerID < len(a.updateSignals) {
		received = a.updateSignals[workerID]
	}
	pollTicker := time.NewTicker(workers.TelegramUpdatePollInterval)
	defer pollTicker.Stop()

	for {
		job, err := a.claimPendingTelegramUpdateForWorker(ctx, workerID, workerCount)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error(
				"failed to claim Telegram update",
				"worker_id",
				workerID,
				"worker_count",
				workerCount,
				"error",
				err,
			)
			select {
			case <-pollTicker.C:
			case <-ctx.Done():
				return
			}
			continue
		}

		if job != nil {
			a.processTelegramUpdateJob(ctx, *job)
			continue
		}

		select {
		case <-received:
		case <-pollTicker.C:
		case <-ctx.Done():
			return
		}
	}
}

func telegramChatAdvisoryLockKey(chatID int64) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(workers.TelegramChatLockPrefix))
	_, _ = h.Write([]byte(strconv.FormatInt(chatID, 10)))
	return int64(h.Sum64())
}

func tryTelegramChatTransactionLock(ctx context.Context, tx *sql.Tx, chatID int64) (bool, error) {
	var acquired bool
	err := tx.QueryRowContext(
		ctx,
		`SELECT pg_try_advisory_xact_lock($1)`,
		telegramChatAdvisoryLockKey(chatID),
	).Scan(&acquired)
	return acquired, err
}

func (a *App) acquireTelegramChatAdvisoryLock(ctx context.Context, chatID int64) (*sql.Conn, int64, error) {
	conn, err := a.lockDatabase().Conn(ctx)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("acquire_telegram_chat_lock", "error").Inc()
		return nil, 0, err
	}

	lockKey := telegramChatAdvisoryLockKey(chatID)
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockKey); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("acquire_telegram_chat_lock", "error").Inc()
		return nil, lockKey, errors.Join(err, storage.DiscardConnection(conn))
	}

	appmetrics.DBOperationsTotal.WithLabelValues("acquire_telegram_chat_lock", "success").Inc()
	return conn, lockKey, nil
}

func releaseTelegramChatAdvisoryLock(ctx context.Context, conn *sql.Conn, lockKey int64) {
	if conn == nil {
		return
	}

	releaseCtx, cancel := finalizationContext(ctx, 2*time.Second)
	defer cancel()

	if err := storage.ReleaseAdvisoryLock(releaseCtx, conn, lockKey); err != nil {
		slog.Error("failed to release telegram chat advisory lock", "error", err)
	}
}

// processTelegramUpdateJob виконує команду. Новий екран і підтвердження кнопки йдуть одночасно:
// блокування чату вже знято, тому екран не чекає ще одного запиту до Telegram.
func (a *App) processTelegramUpdateJob(ctx context.Context, job TelegramUpdateJob) {
	callbacks := a.applyTelegramUpdateJob(ctx, job)
	notify(a.replySignal)
	a.flushCallbackAnswers(callbacks)
}

func (a *App) applyTelegramUpdateJob(ctx context.Context, job TelegramUpdateJob) []telegramCallbackAnswer {
	var update tgbotapi.Update
	if err := json.Unmarshal([]byte(job.Payload), &update); err != nil {
		if markErr := a.markTelegramUpdateFailed(ctx, job, err); markErr != nil {
			slog.Error("failed to persist invalid telegram update", "update_id", job.UpdateID, "error", markErr)
		}
		appmetrics.WebhookUpdatesTotal.WithLabelValues("failed_invalid_payload").Inc()
		return nil
	}
	update = withEditedMessage(update)

	lockCtx, lockCancel := context.WithTimeout(ctx, 10*time.Second)
	lockConn, lockKey, err := a.acquireTelegramChatAdvisoryLock(lockCtx, job.ChatID)
	lockCancel()
	if err != nil {
		a.markTelegramUpdateProcessingError(ctx, job, fmt.Errorf("acquire telegram chat lock: %w", err))
		return nil
	}
	defer releaseTelegramChatAdvisoryLock(ctx, lockConn, lockKey)

	processCtx, processCancel := context.WithTimeout(ctx, 10*time.Second)
	defer processCancel()

	tx, err := a.db.BeginTx(processCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		a.markTelegramUpdateProcessingError(ctx, job, fmt.Errorf("begin telegram update transaction: %w", err))
		return nil
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var processingErr error
	replyCollector := &telegramReplyCollector{}
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				processingErr = fmt.Errorf("telegram update processing panic: %v", recovered)
			}
		}()

		processCtx = withTelegramReplyCollector(processCtx, replyCollector)
		// Чужу команду позначаємо обробленою, не змінюючи версії налаштувань.
		if !a.acceptsTelegramCommand(update.Message) {
			return
		}
		apply, err := allowTelegramMutation(processCtx, tx, job, update)
		if err != nil {
			processingErr = err
			return
		}
		if !apply {
			if update.CallbackQuery != nil {
				a.acknowledgeCallback(processCtx, update.CallbackQuery.ID)
			}
			return
		}
		if err := a.processTelegramUpdateWithDB(processCtx, tx, update); err != nil {
			processingErr = err
			return
		}
		if replyCollector.err != nil {
			processingErr = fmt.Errorf("prepare Telegram reply: %w", replyCollector.err)
		}
	}()

	if processingErr != nil {
		_ = tx.Rollback()
		a.markTelegramUpdateProcessingError(ctx, job, processingErr)
		return nil
	}

	if err := a.completeTelegramUpdateTx(processCtx, tx, job, replyCollector.replies); err != nil {
		_ = tx.Rollback()
		if errors.Is(err, errJobOwnershipLost) {
			slog.Warn("ignored stale telegram update success result", "update_id", job.UpdateID, "attempts", job.Attempts)
			appmetrics.WebhookUpdatesTotal.WithLabelValues("processed_stale_claim").Inc()
			return nil
		}

		slog.Error("failed to persist processed telegram update", "update_id", job.UpdateID, "error", err)
		appmetrics.WebhookUpdatesTotal.WithLabelValues("processed_persist_error").Inc()
		a.markTelegramUpdateProcessingError(ctx, job, err)
		return nil
	}
	if err := tx.Commit(); err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("complete_telegram_update", "error").Inc()
		slog.Error("failed to commit processed telegram update", "update_id", job.UpdateID, "error", err)
		a.markTelegramUpdateProcessingError(ctx, job, err)
		return nil
	}

	observeCompletedTelegramUpdate(len(replyCollector.replies))
	if telegramMutationSetting(update) == "language" {
		a.syncChatMenus(ctx, job.ChatID)
	}
	appmetrics.WebhookUpdatesTotal.WithLabelValues("processed").Inc()
	return replyCollector.callbacks
}

func (a *App) markTelegramUpdateProcessingError(
	ctx context.Context,
	job TelegramUpdateJob,
	processingErr error,
) {
	if job.Attempts >= workers.TelegramUpdateMaxAttempts {
		if markErr := a.markTelegramUpdateFailed(ctx, job, processingErr); markErr != nil {
			if errors.Is(markErr, errJobOwnershipLost) {
				slog.Warn("ignored stale telegram update failure result", "update_id", job.UpdateID, "attempts", job.Attempts)
			} else {
				slog.Error("failed to persist telegram update failure", "update_id", job.UpdateID, "error", markErr)
			}
		}
		appmetrics.WebhookUpdatesTotal.WithLabelValues("failed_exhausted").Inc()
		return
	}

	if markErr := a.markTelegramUpdateRetry(ctx, job, processingErr); markErr != nil {
		if errors.Is(markErr, errJobOwnershipLost) {
			slog.Warn("ignored stale telegram update retry result", "update_id", job.UpdateID, "attempts", job.Attempts)
		} else {
			slog.Error("failed to persist telegram update retry", "update_id", job.UpdateID, "error", markErr)
		}
	}
	appmetrics.WebhookUpdatesTotal.WithLabelValues("retry").Inc()
}

func (a *App) completeTelegramUpdateTx(
	ctx context.Context,
	tx *sql.Tx,
	job TelegramUpdateJob,
	replies []TelegramReply,
) error {

	for sequenceNo, reply := range replies {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO telegram_replies (
				source_update_id,
				sequence_no,
				chat_id,
				operation,
				message_id,
				message_text,
				reply_markup,
				card,
				photo_message,
				status,
				next_attempt_at
			) VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::jsonb, NULLIF($8, '')::jsonb, $9, 'pending', NOW())
			ON CONFLICT (source_update_id, sequence_no) DO NOTHING`,
			job.UpdateID,
			sequenceNo,
			reply.ChatID,
			reply.Operation,
			reply.MessageID,
			reply.Text,
			reply.ReplyMarkup,
			reply.Card,
			reply.PhotoMessage,
		); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("complete_telegram_update", "error").Inc()
			return err
		}
	}

	result, err := tx.ExecContext(
		ctx,
		`UPDATE telegram_updates
		 SET status = 'processed',
		     processed_at = NOW(),
		     claimed_until = NULL,
		     last_error = NULL,
		     updated_at = NOW()
		 WHERE update_id = $1
		 AND status = 'processing'
		 AND attempts = $2`,
		job.UpdateID,
		job.Attempts,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("complete_telegram_update", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "complete_telegram_update"); err != nil {
		return err
	}

	return nil
}

func observeCompletedTelegramUpdate(replyCount int) {
	appmetrics.DBOperationsTotal.WithLabelValues("complete_telegram_update", "success").Inc()
	if replyCount > 0 {
		appmetrics.TelegramRepliesTotal.WithLabelValues("queued").Add(float64(replyCount))
	}
}

func (a *App) markTelegramUpdateRetry(
	ctx context.Context,
	job TelegramUpdateJob,
	processingErr error,
) error {
	dbCtx, dbCancel := finalizationContext(ctx, 5*time.Second)
	defer dbCancel()

	delay := workers.RetryDelay(job.Attempts)
	result, err := a.db.ExecContext(
		dbCtx,
		`UPDATE telegram_updates
		 SET status = 'pending',
		     claimed_until = NULL,
		     next_attempt_at = NOW() + $2::interval,
		     last_error = $3,
		     updated_at = NOW()
		 WHERE update_id = $1
		 AND status = 'processing'
		 AND attempts = $4`,
		job.UpdateID,
		workers.PostgresInterval(delay),
		workers.TruncateError(processingErr.Error(), 500),
		job.Attempts,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_telegram_update_retry", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "mark_telegram_update_retry"); err != nil {
		return err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("mark_telegram_update_retry", "success").Inc()
	return nil
}

func (a *App) markTelegramUpdateFailed(
	ctx context.Context,
	job TelegramUpdateJob,
	processingErr error,
) error {
	dbCtx, dbCancel := finalizationContext(ctx, 5*time.Second)
	defer dbCancel()

	result, err := a.db.ExecContext(
		dbCtx,
		`UPDATE telegram_updates
		 SET status = 'failed',
		     failed_at = NOW(),
		     claimed_until = NULL,
		     last_error = $2,
		     updated_at = NOW()
		 WHERE update_id = $1
		 AND status = 'processing'
		 AND attempts = $3`,
		job.UpdateID,
		workers.TruncateError(processingErr.Error(), 500),
		job.Attempts,
	)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("mark_telegram_update_failed", "error").Inc()
		return err
	}
	if err := ensureCurrentJobClaimUpdated(result, "mark_telegram_update_failed"); err != nil {
		return err
	}

	appmetrics.DBOperationsTotal.WithLabelValues("mark_telegram_update_failed", "success").Inc()
	return nil
}
