//go:build integration

package app

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestIntegrationForeignBotCommandsAreIgnored(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, fake := newFakeTelegramBotWithServer(t, nil)
	a := newIntegrationApp(t, db, bot)
	a.priceAlertsEnabled = true
	for i, tc := range []struct {
		command    string
		subscribed bool
	}{
		{"/subscribe@other_service_bot", false},
		{"/unsubscribe@other_service_bot", true},
		{"/language@other_service_bot", true},
		{"/interval@other_service_bot", true},
		{"/price@other_service_bot", true},
		{"/alerts@other_service_bot BTC +5", true},
	} {
		t.Run(tc.command, func(t *testing.T) {
			chatID := int64(-910100 - i)
			updateID := 910100 + i
			insertSubscriber(t, db, chatID, tc.subscribed, 60, "ua", time.Now().Add(-time.Hour))
			requireSQL(t, db, `INSERT INTO notification_jobs
				(chat_id, language_code, message_text, scheduled_at)
				VALUES ($1, 'ua', 'scheduled message', NOW())`, chatID)
			update := commandUpdateWithID(updateID, chatID, tc.command)
			update.Message.Entities[0].Length = len(strings.Fields(tc.command)[0])
			processOrderedUpdateForTest(t, a, update)
			assertSubscribed(t, db, chatID, tc.subscribed)
			assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers
				WHERE chat_id = $1 AND interval_minutes = 60 AND language_code = 'ua'`, chatID)
			assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM telegram_mutation_versions WHERE chat_id = $1`, chatID)
			assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = $1`, chatID)
			assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE chat_id = $1 AND status = 'pending'`, chatID)
			assertTelegramReplyCount(t, db, int64(updateID), 0)
		})
	}
	if fake.callCount("sendMessage") != 0 {
		t.Fatal("foreign bot commands sent Telegram replies")
	}
}

func TestIntegrationForeignBotCommandDoesNotSupersedeOwnCommand(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	const chatID int64 = -910200
	insertSubscriber(t, db, chatID, false, 60, "ua", time.Now())
	processOrderedUpdateForTest(t, a, commandUpdateWithID(910202, chatID, "/unsubscribe@other_service_bot"))
	processOrderedUpdateForTest(t, a, commandUpdateWithID(910201, chatID, "/subscribe@Integration_Bot"))
	assertSubscribed(t, db, chatID, true)
	assertTelegramReplyCount(t, db, 910201, 1)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_mutation_versions
		WHERE chat_id = $1 AND setting = 'subscription' AND update_id = 910201`, chatID)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(910203, chatID, "/unsubscribe"))
	assertSubscribed(t, db, chatID, false)
	assertTelegramReplyCount(t, db, 910203, 1)
}

func TestIntegrationDirectHandlerIgnoresForeignBotCommand(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, fake := newFakeTelegramBotWithServer(t, nil)
	a := newIntegrationApp(t, db, bot)
	const chatID int64 = -910300
	insertSubscriber(t, db, chatID, true, 60, "ua", time.Now())
	if err := a.processTelegramUpdateWithDB(context.Background(), db,
		commandUpdate(chatID, "/unsubscribe@other_service_bot")); err != nil {
		t.Fatal(err)
	}
	assertSubscribed(t, db, chatID, true)
	if fake.callCount("sendMessage") != 0 {
		t.Fatal("direct handler replied to a foreign bot command")
	}
}
