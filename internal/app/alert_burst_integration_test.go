//go:build integration

package app

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

// newBurstApp ставить чату 5 алерти на падіння BTC, ETH і SOL на 5% та дає ціни, за яких вони спрацюють.
func newBurstApp(t *testing.T) (*App, *sql.DB, *photoTelegram) {
	t.Helper()
	a, db, telegram := newCardApp(t)
	for symbol, price := range map[string]float64{"ETHUSDT": 1700, "SOLUSDT": 60, "BNBUSDT": 500} {
		setPriceForTest(t, a, symbol, price)
		a.priceCache.StoreHistory(symbol, historyForTest(price, time.Now().UTC()))
	}
	for i, coin := range []string{"BTC", "ETH", "SOL", "BNB"} {
		processAlertCommandForTest(t, a, 100+i, 5, "/alerts "+coin+" -5")
	}
	deliverAllRepliesForTest(t, a)
	telegram.take()
	telegram.lastID = 500
	return a, db, telegram
}

func fireForTest(t *testing.T, a *App, symbol string, price float64) {
	t.Helper()
	if n, err := evaluatePriceAlertQuoteForTest(a, symbol, price); n != 1 || err != nil {
		t.Fatalf("fire %s: %d, %v", symbol, n, err)
	}
}

func methodsForTest(calls []telegramCall) string {
	methods := make([]string, len(calls))
	for i, call := range calls {
		methods[i] = call.method + call.messageID
	}
	return strings.Join(methods, " ")
}

func TestIntegrationAlertsFiredTogetherAreOneMessage(t *testing.T) {
	a, db, telegram := newBurstApp(t)
	fireForTest(t, a, "BTCUSDT", 59100)
	fireForTest(t, a, "ETHUSDT", 1610)
	fireForTest(t, a, "SOLUSDT", 56.9)

	// Три обробники водночас: повідомлення все одно одне.
	var running sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	for range workers.NotificationWorkerCount {
		running.Add(1)
		go a.alertWorker(ctx, &running)
	}
	eventuallyForTest(t, 5*time.Second, "delivery of all alerts", func() bool {
		var sent int
		if err := db.QueryRow(`SELECT COUNT(*) FROM notification_jobs WHERE status = 'sent'`).Scan(&sent); err != nil {
			t.Fatal(err)
		}
		return sent == 3
	})
	cancel()
	running.Wait()

	calls := telegram.take()
	if len(calls) != 1 || calls[0].method != "sendPhoto" || !strings.HasPrefix(calls[0].text, "*Ринок падає: 3 твої рівні*\nЗібрав в одне повідомлення.") ||
		!strings.Contains(calls[0].markup, `"callback_data":"alerts_all_-5_BTC_ETH_SOL"`) || strings.Contains(calls[0].markup, "Переслати") {
		t.Fatalf("burst: %+v", calls)
	}
	assertSQLCount(t, db, 3, `SELECT COUNT(*) FROM notification_jobs WHERE telegram_message_id = 501 AND photo_file_id IS NULL AND attempts = 1`)

	// Одна кнопка ставить наступний крок для всіх трьох монет.
	tapPhotoForTest(t, a, 200, 5, "alerts_all_-5_BTC_ETH_SOL")
	deliverAllRepliesForTest(t, a)
	calls = telegram.take()
	if len(calls) != 1 || !strings.Contains(calls[0].text, "Напишу, щойно ціна дійде до будь-якого з цих рівнів.") ||
		!strings.Contains(calls[0].markup, "alerts_undo_BTC_5_6_7") {
		t.Fatalf("follow all: %+v", calls)
	}
	assertSQLCount(t, db, 3, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND id IN (5, 6, 7) AND change_percent = -5`)
	tapPhotoForTest(t, a, 201, 5, "alerts_undo_BTC_5_6_7")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
}

func TestIntegrationNextAlertReplacesTheRecentMessage(t *testing.T) {
	a, db, telegram := newBurstApp(t)
	fireForTest(t, a, "BTCUSDT", 59100)
	deliverAllNotificationsForTest(t, a)
	first := telegram.take()
	if methodsForTest(first) != "sendPhoto" || !strings.Contains(first[0].text, "BTC −5%. Опустився до $59 160") || !strings.Contains(first[0].markup, "Переслати другу") {
		t.Fatalf("single alert: %+v", first)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE telegram_message_id = 501 AND photo_file_id = 'card-501'`)

	fireForTest(t, a, "ETHUSDT", 1610)
	deliverAllNotificationsForTest(t, a)
	// Спершу надходить нове повідомлення, і лише потім зникає старе.
	second := telegram.take()
	if methodsForTest(second) != "sendPhoto deleteMessage501" || !strings.HasPrefix(second[0].text, "*Ринок падає: 2 твої рівні*") {
		t.Fatalf("combined: %+v", second)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM notification_jobs WHERE telegram_message_id = 502 AND status = 'sent'`)

	// Після натискання кнопки на повідомленні вже інший екран: його не чіпаємо.
	update := orderedCallback(300, 5, "alerts_list")
	update.CallbackQuery.Message.MessageID = 502
	processOrderedUpdateForTest(t, a, update)
	deliverAllRepliesForTest(t, a)
	telegram.take()
	fireForTest(t, a, "SOLUSDT", 56.9)
	deliverAllNotificationsForTest(t, a)
	if third := telegram.take(); methodsForTest(third) != "sendPhoto" || !strings.Contains(third[0].text, "SOL −5%. Опустився до $57.00") {
		t.Fatalf("after a press: %+v", third)
	}

	// Повідомлення, надіслане давно, теж лишається.
	requireSQL(t, db, `UPDATE notification_jobs SET sent_at = sent_at - INTERVAL '11 minutes'`)
	fireForTest(t, a, "BNBUSDT", 474)
	deliverAllNotificationsForTest(t, a)
	if fourth := telegram.take(); methodsForTest(fourth) != "sendPhoto" {
		t.Fatalf("after 11 minutes: %+v", fourth)
	}
}

func TestIntegrationBurstOfOneCoinKeepsExactLevels(t *testing.T) {
	a, _, telegram := newCardApp(t)
	telegram.lastID = 500
	processAlertCommandForTest(t, a, 100, 5, "/alerts BTC -5")
	processAlertCommandForTest(t, a, 101, 5, "/alerts BTC -6")
	deliverAllRepliesForTest(t, a)
	telegram.take()
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 58500); n != 2 || err != nil {
		t.Fatalf("fire: %d, %v", n, err)
	}
	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if methodsForTest(calls) != "sendPhoto" || !strings.HasPrefix(calls[0].text, "*BTC падає: 2 твої рівні*") || !strings.Contains(calls[0].markup, "Далі $54 990") {
		t.Fatalf("one coin: %+v", calls)
	}
}

func TestIntegrationLongBurstStartsANewMessage(t *testing.T) {
	a, db, telegram := newCardApp(t)
	telegram.lastID = 500
	for i := range maxBurstAlerts + 2 {
		processAlertCommandForTest(t, a, 100+i, 5, fmt.Sprintf("/alerts BTC -%d", i+1))
	}
	deliverAllRepliesForTest(t, a)
	telegram.take()
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 50000); n != maxBurstAlerts+2 || err != nil {
		t.Fatalf("fire: %d, %v", n, err)
	}
	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if methodsForTest(calls) != "sendPhoto sendPhoto" || !strings.Contains(calls[0].text, "6 твоїх рівнів") || !strings.Contains(calls[1].text, "2 твої рівні") {
		t.Fatalf("long burst: %+v", calls)
	}
	assertSQLCount(t, db, maxBurstAlerts+2, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'sent'`)
}

func TestIntegrationFailedBurstIsRetriedWhole(t *testing.T) {
	a, db, telegram := newBurstApp(t)
	fireForTest(t, a, "BTCUSDT", 59100)
	fireForTest(t, a, "ETHUSDT", 1610)
	telegram.reject = func(string) string { return `{"ok":false,"error_code":502,"description":"Bad Gateway"}` }
	job, err := a.claimPendingNotificationJob(context.Background())
	if err != nil || job == nil {
		t.Fatalf("claim: %+v, %v", job, err)
	}
	if other, err := a.claimPendingNotificationJob(context.Background()); other != nil || err != nil {
		t.Fatalf("second alert of the chat is claimed separately: %+v, %v", other, err)
	}
	a.processNotificationJob(context.Background(), *job)
	telegram.take()
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'pending' AND attempts = 1 AND next_attempt_at > NOW()`)

	telegram.reject = nil
	requireSQL(t, db, `UPDATE notification_jobs SET next_attempt_at = NOW()`)
	deliverAllNotificationsForTest(t, a)
	if calls := telegram.take(); methodsForTest(calls) != "sendPhoto" || !strings.Contains(calls[0].text, "2 твої рівні") {
		t.Fatalf("retry: %+v", calls)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'sent'`)
}

func TestIntegrationBurstWithoutCardsIsReadableText(t *testing.T) {
	a, db, telegram := newBurstApp(t)
	a.priceCardsEnabled = false
	fireForTest(t, a, "BTCUSDT", 59100)
	fireForTest(t, a, "ETHUSDT", 1610)
	requireSQL(t, db, `UPDATE notification_jobs SET scheduled_at = NOW() - INTERVAL '5 minutes'`)
	processOrderedUpdateForTest(t, a, orderedCallback(300, 5, "alerts_del_1")) // Скасований алерт у спільне не потрапляє.
	deliverAllRepliesForTest(t, a)
	telegram.take()
	deliverAllNotificationsForTest(t, a)
	if calls := telegram.take(); methodsForTest(calls) != "sendMessage" || !strings.Contains(calls[0].text, "ETH −5%. Опустився до $1 615") {
		t.Fatalf("canceled alert: %+v", calls)
	}

	fireForTest(t, a, "SOLUSDT", 56.9)
	requireSQL(t, db, `UPDATE notification_jobs SET scheduled_at = NOW() - INTERVAL '5 minutes'`)
	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if !strings.HasPrefix(methodsForTest(calls), "sendMessage deleteMessage50") {
		t.Fatalf("combined text: %+v", calls)
	}
	for _, want := range []string{"*Ринок падає: 2 твої рівні*", "ETH ▼ $1 615 · о ", "ціна $1 610, це 73 641 ₴", "SOL ▼ $57.00", "Стежити далі?"} {
		if !strings.Contains(calls[0].text, want) {
			t.Errorf("no %q in %q", want, calls[0].text)
		}
	}
}
