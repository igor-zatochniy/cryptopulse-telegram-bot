//go:build integration

package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

func sendWebhookForTest(t *testing.T, a *App, body string) int {
	t.Helper()
	recorder := httptest.NewRecorder()
	a.handleWebhook(recorder, httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body)))
	return recorder.Code
}

func TestIntegrationPriceAlertSurvivesTelegramOutage(t *testing.T) {
	db := setupIntegrationDB(t)
	var available atomic.Bool
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, func(int64) fakeTelegramResponse {
		if available.Load() {
			return fakeTelegramResponse{OK: true}
		}
		return fakeTelegramResponse{ErrorCode: http.StatusBadGateway, Description: "Bad Gateway"}
	}))
	a.priceAlertsEnabled = true
	processAlertCommandForTest(t, a, 600, 6000, "/alerts BTC +5")
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 106); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	for attempt := 1; attempt <= 4*workers.NotificationJobMaxAttempts; attempt++ {
		if attempt == 4*workers.NotificationJobMaxAttempts {
			available.Store(true)
		}
		job, err := a.claimPendingNotificationJob(context.Background())
		if err != nil || job == nil {
			t.Fatalf("attempt %d: %v, %v", attempt, job, err)
		}
		a.processNotificationJob(context.Background(), *job)
		requireSQL(t, db, `UPDATE notification_jobs SET next_attempt_at = NOW() WHERE status = 'pending'`)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'sent'`)
}

func TestIntegrationWebhookDoesNotWaitForSharedStreamRow(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SELECT 1 FROM telegram_update_stream FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if inserted, err := a.saveTelegramUpdate(ctx, commandUpdateWithID(700, 7000, "/price"), []byte(`{}`)); err != nil || !inserted {
		t.Fatalf("webhook waited for another webhook: %v, %v", inserted, err)
	}
}

func TestIntegrationStreamEpochChangesOnceUnderConcurrency(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	requireSQL(t, db, `UPDATE telegram_update_stream SET last_received_at = clock_timestamp() - INTERVAL '8 days'`)
	var wg sync.WaitGroup
	errs := make(chan error, 30)
	for i := range 30 {
		wg.Go(func() {
			_, err := a.saveTelegramUpdate(context.Background(), commandUpdateWithID(800+i, int64(8000+i), "/price"), []byte(`{}`))
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	assertSQLCount(t, db, 1, `SELECT epoch FROM telegram_update_stream`)
	assertSQLCount(t, db, 30, `SELECT COUNT(*) FROM telegram_updates WHERE stream_epoch = 1`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_update_stream WHERE last_received_at > NOW() - INTERVAL '1 minute'`)

	// Позначка часу оновлюється рідко, але не відстає більш ніж на годину.
	requireSQL(t, db, `UPDATE telegram_update_stream SET last_received_at = clock_timestamp() - INTERVAL '61 minutes'`)
	if _, err := a.saveTelegramUpdate(context.Background(), commandUpdateWithID(900, 9000, "/price"), []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_update_stream WHERE epoch = 1 AND last_received_at > NOW() - INTERVAL '1 minute'`)
}

func TestIntegrationWebhookDoesNotStoreOrdinaryMessages(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	const chat = `"chat":{"id":1000,"type":"group"}`
	for _, body := range []string{
		`{"update_id":1001,"message":{"message_id":1,"date":1,"text":"private text",` + chat + `}}`,
		`{"update_id":1002,"edited_message":{"message_id":1,"date":1,"text":"private text",` + chat + `}}`,
		`{"update_id":1003,"channel_post":{"message_id":1,"date":1,"text":"private text",` + chat + `}}`,
	} {
		if code := sendWebhookForTest(t, a, body); code != http.StatusOK {
			t.Fatalf("status %d for %s", code, body)
		}
	}
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM telegram_updates`)
	for _, body := range []string{
		`{"update_id":1004,"message":{"message_id":1,"date":1,"text":"/price","entities":[{"type":"bot_command","offset":0,"length":6}],` + chat + `}}`,
		`{"update_id":1005,"callback_query":{"id":"1","from":{"id":1},"data":"refresh_price","message":{"message_id":1,"date":1,` + chat + `}}}`,
		`{"update_id":1006,"message":{"message_id":1,"date":1,"migrate_to_chat_id":-1001,` + chat + `}}`,
	} {
		if code := sendWebhookForTest(t, a, body); code != http.StatusOK {
			t.Fatalf("status %d for %s", code, body)
		}
	}
	assertSQLCount(t, db, 3, `SELECT COUNT(*) FROM telegram_updates`)
}

func TestIntegrationCronDrainsMoreThanOneBatch(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	runCron := func() int {
		recorder := httptest.NewRecorder()
		a.handleCron(recorder, httptest.NewRequest(http.MethodPost, "/cron", nil))
		return recorder.Code
	}
	requireSQL(t, db, `INSERT INTO subscribers (chat_id, interval_minutes, last_sent, language_code, is_subscribed)
		SELECT n, 1, NOW() - INTERVAL '10 minutes', (ARRAY['ua','en','ru'])[1 + n % 3], TRUE FROM generate_series(1, 650) AS n`)
	if code := runCron(); code != http.StatusAccepted {
		t.Fatalf("cron status %d", code)
	}
	limit := workers.CronBatchLimit * workers.CronMaxBatchesPerRun
	assertSQLCount(t, db, limit, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'pending' AND next_attempt_at = scheduled_at`)
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM notification_jobs AS nj JOIN subscribers AS s USING (chat_id)
		WHERE nj.language_code <> s.language_code`)
	if code := runCron(); code != http.StatusAccepted {
		t.Fatalf("second cron status %d", code)
	}
	assertSQLCount(t, db, 650, `SELECT COUNT(DISTINCT chat_id) FROM notification_jobs`)
	if code := runCron(); code != http.StatusOK {
		t.Fatalf("idle cron status %d", code)
	}
}

func TestIntegrationCronKeepsCommittedBatchesAfterError(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	requireSQL(t, db, `INSERT INTO subscribers (chat_id, interval_minutes, last_sent, language_code, is_subscribed)
		SELECT n, 1, NOW() - INTERVAL '2 days' + n * INTERVAL '1 minute', 'ua', TRUE FROM generate_series(1, 150) AS n`)
	requireSQL(t, db, `ALTER TABLE notification_jobs ADD CONSTRAINT reject_job CHECK (chat_id <> 150)`)
	recorder := httptest.NewRecorder()
	a.handleCron(recorder, httptest.NewRequest(http.MethodPost, "/cron", nil))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("cron status %d", recorder.Code)
	}
	assertSQLCount(t, db, 100, `SELECT COUNT(*) FROM notification_jobs`)
	assertSQLCount(t, db, 100, `SELECT COUNT(*) FROM subscribers WHERE cron_claimed_until IS NOT NULL`)
}

func TestIntegrationPriceAlertsAreDeliveredBeforeCronBacklog(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	a.priceAlertsEnabled = true
	insertSubscriber(t, db, 1101, true, 1, "ua", time.Now().Add(-time.Hour))
	if n, err := a.createDueNotificationJobs(context.Background()); n != 1 || err != nil {
		t.Fatalf("cron: %d, %v", n, err)
	}
	processAlertCommandForTest(t, a, 1100, 1102, "/alerts BTC +5")
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 106); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	job, err := a.claimPendingNotificationJob(context.Background())
	if err != nil || job == nil || job.Kind != notificationPriceAlert {
		t.Fatalf("first claim: %+v, %v", job, err)
	}
}

func TestIntegrationInvalidPriceAlertDoesNotBlockBatch(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	a.priceAlertsEnabled = true
	requireSQL(t, db, `INSERT INTO price_alerts
		(chat_id, source_update_id, symbol, language_code, change_percent, base_price, base_price_at, target_price, created_at)
		SELECT 1200 + n % 50, n, 'BTCUSDT', 'ua', 1 + n / 50, 100, NOW() - INTERVAL '2 seconds', 101 + n / 50, NOW() - INTERVAL '2 seconds'
		FROM generate_series(0, 249) AS n`)
	requireSQL(t, db, `ALTER TABLE notification_jobs ADD CONSTRAINT reject_alert CHECK (price_alert_id <> 3)`)
	n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 110)
	if n != 249 || err == nil {
		t.Fatalf("triggered %d alerts with error %v, want 249 and a reported failure", n, err)
	}
	assertSQLCount(t, db, 249, `SELECT COUNT(*) FROM notification_jobs WHERE kind = 'price_alert' AND message_text LIKE '%BTC%110%'`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alert_crossings WHERE alert_id = 3`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)

	requireSQL(t, db, `ALTER TABLE notification_jobs DROP CONSTRAINT reject_alert`)
	if n, err := a.processPriceAlertCrossings(context.Background()); n != 1 || err != nil {
		t.Fatalf("retry: %d, %v", n, err)
	}
}

func TestIntegrationRejectedEditDoesNotDelayNextReply(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/editMessageText") {
			_, _ = fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":1,"date":1,"chat":{"id":1300,"type":"private"}}}`)
	}))
	defer server.Close()
	a.bot.SetAPIEndpoint(server.URL + "/bot%s/%s")

	refresh := orderedCallback(1301, 1300, "refresh_price")
	refresh.CallbackQuery.Message.MessageID = 55
	refresh.CallbackQuery.Message.Date = 1
	processOrderedUpdateForTest(t, a, refresh)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(1302, 1300, "/price"))
	deliverAllRepliesForTest(t, a)
	assertTelegramReplyState(t, db, 1301, "failed", 1)
	assertTelegramReplyState(t, db, 1302, "sent", 1)
}
