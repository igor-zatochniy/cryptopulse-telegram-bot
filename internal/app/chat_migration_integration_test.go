//go:build integration

package app

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const (
	oldGroupID int64 = -5001
	newGroupID int64 = -1005001
)

// newUpgradedGroupBot відповідає як Telegram після перетворення групи: старий ID відхиляється з migrate_to_chat_id.
func newUpgradedGroupBot(t *testing.T) (*tgbotapi.BotAPI, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var delivered []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Test","username":"integration_bot"}}`)
		case !strings.HasSuffix(r.URL.Path, "Message") && !strings.HasSuffix(r.URL.Path, "editMessageText"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
		case r.FormValue("chat_id") == fmt.Sprint(oldGroupID):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":"Bad Request: group chat was upgraded to a supergroup chat","parameters":{"migrate_to_chat_id":%d}}`, newGroupID)
		default:
			mu.Lock()
			delivered = append(delivered, r.FormValue("chat_id")+" "+r.FormValue("text"))
			mu.Unlock()
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":1,"date":1,"chat":{"id":1,"type":"supergroup"}}}`)
		}
	}))
	t.Cleanup(server.Close)
	bot, err := tgbotapi.NewBotAPIWithClient(integrationBotToken, server.URL+"/bot%s/%s", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return bot, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), delivered...)
	}
}

func deliverAllNotificationsForTest(t *testing.T, a *App) {
	t.Helper()
	for range 20 {
		job, err := a.claimPendingNotificationJob(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			return
		}
		a.processNotificationJob(context.Background(), *job)
	}
	t.Fatal("notification queue does not drain")
}

func deliverAllRepliesForTest(t *testing.T, a *App) {
	t.Helper()
	for range 20 {
		job, err := a.claimPendingTelegramReply(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			return
		}
		a.processTelegramReply(context.Background(), *job)
	}
	t.Fatal("reply queue does not drain")
}

func assertOldGroupIsEmpty(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, query := range []string{
		`SELECT COUNT(*) FROM subscribers WHERE chat_id = $1`,
		`SELECT COUNT(*) FROM price_alerts WHERE chat_id = $1`,
		`SELECT COUNT(*) FROM telegram_mutation_versions WHERE chat_id = $1`,
		`SELECT COUNT(*) FROM notification_jobs WHERE chat_id = $1 AND status IN ('pending', 'sending')`,
		`SELECT COUNT(*) FROM telegram_replies WHERE chat_id = $1 AND status IN ('pending', 'sending')`,
	} {
		assertSQLCount(t, db, 0, query, oldGroupID)
	}
}

func groupUpgradeUpdate(updateID int) tgbotapi.Update {
	return tgbotapi.Update{UpdateID: updateID, Message: &tgbotapi.Message{
		MessageID: 9, Chat: &tgbotapi.Chat{ID: oldGroupID, Type: "group"}, MigrateToChatID: newGroupID,
	}}
}

func TestIntegrationGroupUpgradeMessageMovesChatData(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, delivered := newUpgradedGroupBot(t)
	a := newIntegrationApp(t, db, bot)
	a.priceAlertsEnabled = true

	processOrderedUpdateForTest(t, a, commandUpdateWithID(100, oldGroupID, "/subscribe"))
	processOrderedUpdateForTest(t, a, orderedCallback(101, oldGroupID, "int_5"))
	processOrderedUpdateForTest(t, a, orderedCallback(102, oldGroupID, "setlang_en"))
	processAlertCommandForTest(t, a, 103, oldGroupID, "/alerts BTC +5")
	processAlertCommandForTest(t, a, 104, oldGroupID, "/alerts ETH +5")
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 106); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	requireSQL(t, db, `UPDATE subscribers SET last_sent = NOW() - INTERVAL '1 hour'`)
	if n, err := a.createCronNotificationJobs(context.Background()); n != 1 || err != nil {
		t.Fatalf("cron: %d, %v", n, err)
	}
	// Worker уже забрав алерт, але ще чекає chat lock, який утримує inbox.
	claimed, err := a.claimPendingNotificationJob(context.Background())
	if err != nil || claimed == nil || claimed.Kind != notificationPriceAlert {
		t.Fatalf("claim price alert first: %+v, %v", claimed, err)
	}

	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(105))
	assertOldGroupIsEmpty(t, db)
	assertSubscriberState(t, db, newGroupID, true, 5, "en")
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = $1`, newGroupID)
	assertSQLCount(t, db, 3, `SELECT COUNT(*) FROM telegram_mutation_versions WHERE chat_id = $1`, newGroupID)

	a.processNotificationJob(context.Background(), *claimed)
	if got := delivered(); len(got) != 0 {
		t.Fatalf("stale worker delivered %q", got)
	}
	if n, err := a.createCronNotificationJobs(context.Background()); n != 1 || err != nil {
		t.Fatalf("cron after upgrade: %d, %v", n, err)
	}
	deliverAllNotificationsForTest(t, a)
	got := delivered()
	if len(got) != 2 || !strings.Contains(got[0], "BTC +5%. Reached") || !strings.Contains(got[1], "Scheduled update") {
		t.Fatalf("delivered %q", got)
	}
	for _, message := range got {
		if !strings.HasPrefix(message, fmt.Sprint(newGroupID)+" ") {
			t.Fatalf("message went to the wrong chat: %q", message)
		}
	}

	// Повторна доставка service message нічого не змінює.
	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(106))
	assertSubscriberState(t, db, newGroupID, true, 5, "en")
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = $1`, newGroupID)
}

// Групи, перетворені до цього виправлення, service message уже не отримають: їх переносить відповідь на send.
func TestIntegrationSendErrorMovesAlreadyUpgradedGroup(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, delivered := newUpgradedGroupBot(t)
	a := newIntegrationApp(t, db, bot)
	a.priceAlertsEnabled = true
	insertSubscriber(t, db, oldGroupID, true, 1, "ua", time.Now().Add(-time.Hour))
	processAlertCommandForTest(t, a, 200, oldGroupID, "/alerts BTC +5")
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 106); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}

	deliverAllNotificationsForTest(t, a)
	assertOldGroupIsEmpty(t, db)
	assertSubscriberState(t, db, newGroupID, true, 1, "ua")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'sent' AND kind = 'price_alert'`)

	deliverAllRepliesForTest(t, a)
	if got := delivered(); len(got) != 2 {
		t.Fatalf("delivered %q, want the alert and the command reply", got)
	}
}

func TestIntegrationReplyErrorMovesUpgradedGroup(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, delivered := newUpgradedGroupBot(t)
	a := newIntegrationApp(t, db, bot)
	refresh := orderedCallback(300, oldGroupID, "refresh_price")
	refresh.CallbackQuery.Message.MessageID = 7
	refresh.CallbackQuery.Message.Date = 1
	processOrderedUpdateForTest(t, a, refresh)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(301, oldGroupID, "/subscribe"))

	deliverAllRepliesForTest(t, a)
	assertOldGroupIsEmpty(t, db)
	assertSubscribed(t, db, newGroupID, true)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_replies WHERE status = 'failed' AND operation = 'edit_message'`)
	if got := delivered(); len(got) != 1 {
		t.Fatalf("delivered %q, want one reply in the new chat", got)
	}
}

func TestIntegrationGroupUpgradeKeepsNewerSupergroupSettings(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, _ := newUpgradedGroupBot(t)
	a := newIntegrationApp(t, db, bot)
	a.priceAlertsEnabled = true

	processOrderedUpdateForTest(t, a, commandUpdateWithID(400, oldGroupID, "/subscribe"))
	processAlertCommandForTest(t, a, 401, oldGroupID, "/alerts BTC +5")
	processAlertCommandForTest(t, a, 402, oldGroupID, "/alerts BTC +10")
	processOrderedUpdateForTest(t, a, commandUpdateWithID(410, newGroupID, "/subscribe"))
	processOrderedUpdateForTest(t, a, commandUpdateWithID(411, newGroupID, "/unsubscribe"))
	processAlertCommandForTest(t, a, 412, newGroupID, "/alerts BTC +5")

	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(420))
	assertOldGroupIsEmpty(t, db)
	assertSubscribed(t, db, newGroupID, false)
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = $1 AND status = 'active'`, newGroupID)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = $1 AND status = 'canceled'`, newGroupID)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_mutation_versions
		WHERE chat_id = $1 AND setting = 'subscription' AND update_id = 411`, newGroupID)
}

// Без версій порядок команд невідомий, тому наявний вибір супергрупи не змінюємо.
func TestIntegrationGroupUpgradeDoesNotResubscribeWithoutProof(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, _ := newUpgradedGroupBot(t)
	a := newIntegrationApp(t, db, bot)
	insertSubscriber(t, db, oldGroupID, true, 5, "ua", time.Now())
	insertSubscriber(t, db, newGroupID, false, 60, "en", time.Now())
	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(500))
	assertNoSubscriberRow(t, db, oldGroupID)
	assertSubscriberState(t, db, newGroupID, false, 60, "en")
}

func TestIntegrationFailedChatMigrationKeepsNotificationRetryable(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, delivered := newUpgradedGroupBot(t)
	a := newIntegrationApp(t, db, bot)
	insertSubscriber(t, db, oldGroupID, true, 1, "ua", time.Now().Add(-time.Hour))
	requireSQL(t, db, `ALTER TABLE subscribers ADD CONSTRAINT reject_new_group CHECK (chat_id <> -1005001)`)
	if n, err := a.createCronNotificationJobs(context.Background()); n != 1 || err != nil {
		t.Fatalf("cron: %d, %v", n, err)
	}
	job, err := a.claimPendingNotificationJob(context.Background())
	if err != nil || job == nil {
		t.Fatalf("claim: %v, %v", job, err)
	}
	a.processNotificationJob(context.Background(), *job)
	assertSubscribed(t, db, oldGroupID, true)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'pending' AND chat_id = $1`, oldGroupID)
	if got := delivered(); len(got) != 0 {
		t.Fatalf("delivered %q", got)
	}
}
