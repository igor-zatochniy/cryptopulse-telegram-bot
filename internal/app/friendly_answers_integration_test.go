//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// answersForTest проводить update повним шляхом: webhook, черга, обробка, відповідь.
func answersForTest(t *testing.T, a *App, telegram *photoTelegram, update tgbotapi.Update) []telegramCall {
	t.Helper()
	payload, err := json.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	if code := sendWebhookForTest(t, a, string(payload)); code != http.StatusOK {
		t.Fatalf("webhook status %d", code)
	}
	job, err := a.claimPendingTelegramUpdateForWorker(context.Background(), 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if job == nil {
		return nil
	}
	a.processTelegramUpdateJob(context.Background(), *job)
	deliverAllRepliesForTest(t, a)
	return telegram.take()
}

func privateMessageForTest(id int, text string) *tgbotapi.Message {
	message := &tgbotapi.Message{MessageID: id, Date: 1, Text: text, Chat: &tgbotapi.Chat{ID: 5, Type: "private"}}
	if strings.HasPrefix(text, "/") {
		message.Entities = []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(strings.Fields(text)[0])}}
	}
	return message
}

func TestIntegrationBotNeverLeavesAPersonWithoutAnAnswer(t *testing.T) {
	a, _, telegram := newCardApp(t)
	voice, sticker := privateMessageForTest(3, ""), privateMessageForTest(4, "")
	voice.Voice, sticker.Sticker = &tgbotapi.Voice{FileID: "v"}, &tgbotapi.Sticker{FileID: "s"}
	for i, tc := range []struct {
		message       *tgbotapi.Message
		reply, markup string
	}{
		{privateMessageForTest(1, "/unknown"), "*Такої команди немає*", "alerts_coin_BTC"},
		{privateMessageForTest(2, "/START"), "*Написати, коли BTC зрушить на 5%?*", "alerts_both_BTC"},
		{voice, "*Розумію лише текст*", "alerts_coin_BTC"},
		{sticker, "*Розумію лише текст*", "alerts_coin_BTC"},
		{privateMessageForTest(5, "/stats"), "*Такої команди немає*", "alerts_coin_BTC"},
		{privateMessageForTest(6, "doge 0.5"), "*DOGE поки не відстежую*\nСтежу за BTC, ETH, SOL і BNB.", "alerts_coin_SOL"},
		{privateMessageForTest(7, "usdt 45"), "*USDT поки не відстежую*", "alerts_coin_SOL"},
		{privateMessageForTest(8, "/alerts XRP +5"), "*XRP поки не відстежую*", "alerts_coin_SOL"},
		{privateMessageForTest(9, "/alerts КУКУ +5"), "*Цю монету поки не відстежую*", "alerts_coin_SOL"},
		{privateMessageForTest(10, "/alerts BTC abc 5 6"), "*Не зрозумів рівень*", "alerts_coin_BTC"},
		{privateMessageForTest(11, "btc +5000%"), "*+5000% це забагато*\nВгору можна до 1000%, вниз до 99%.", "alerts_set_BTC"},
		{privateMessageForTest(12, "btc -100%"), "*−100% це забагато*", "alerts_set_BTC"},
	} {
		calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 100 + i, Message: tc.message})
		if len(calls) != 1 || !strings.HasPrefix(calls[0].text, tc.reply) || !strings.Contains(calls[0].markup, tc.markup) {
			t.Errorf("%d %q: %+v", i, tc.message.Text, calls)
		}
	}
}

func TestIntegrationAlbumGetsOneAnswer(t *testing.T) {
	a, _, telegram := newCardApp(t)
	answers := 0
	for i, album := range []string{"first", "first", "first", "second"} {
		photo := privateMessageForTest(i+1, "")
		photo.Photo, photo.MediaGroupID = []tgbotapi.PhotoSize{{FileID: "p"}}, album
		answers += len(answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 100 + i, Message: photo}))
	}
	if answers != 2 {
		t.Errorf("%d answers to two albums", answers)
	}
}

func TestIntegrationGroupsStayQuietAboutCommandsOfOtherBots(t *testing.T) {
	a, _, telegram := newCardApp(t)
	for i, tc := range []struct {
		text    string
		answers int
	}{{"/unknown", 0}, {"/unknown@" + a.bot.Self.UserName, 1}, {"/unknown@other_bot", 0}, {"/stats", 0}} {
		message := privateMessageForTest(i+1, tc.text)
		message.Chat = &tgbotapi.Chat{ID: -7, Type: "group"}
		if calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 100 + i, Message: message}); len(calls) != tc.answers {
			t.Errorf("%s: %+v", tc.text, calls)
		}
	}
}

func TestIntegrationEditedMessageReplacesItsAlert(t *testing.T) {
	a, db, telegram := newCardApp(t) // BTC 62274
	active := func(want string) {
		t.Helper()
		var got string
		if err := db.QueryRow(`SELECT COALESCE(string_agg(target_price::text, ',' ORDER BY target_price), '') FROM price_alerts WHERE status = 'active'`).Scan(&got); err != nil || got != want {
			t.Fatalf("active levels = %q, want %q, error = %v", got, want, err)
		}
	}
	edit := func(id, message int, text string) telegramCall {
		t.Helper()
		calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: id, EditedMessage: privateMessageForTest(message, text)})
		if len(calls) != 1 {
			t.Fatalf("edit to %q: %+v", text, calls)
		}
		return calls[0]
	}
	answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 1, Message: privateMessageForTest(1, "btc 80000")})
	answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 2, Message: privateMessageForTest(2, "btc 70000")})
	active("70000,80000")

	if got := edit(3, 2, "btc 71000").text; !strings.HasPrefix(got, "*Готово. Графіки можна закрити*\n\nПопередній рівень із цього повідомлення прибрано.\nНапишу, коли BTC дійде до *$71 000*.") {
		t.Errorf("first edit: %q", got)
	}
	active("71000,80000")
	// Друга правка замінює те, що поставила перша; незрозуміла й далека нічого не прибирають.
	edit(4, 2, "btc 72000")
	active("72000,80000")
	edit(5, 2, "привіт")
	edit(6, 2, "btc 5")
	active("72000,80000")
	requireSQL(t, db, `UPDATE price_alerts SET created_at = created_at - INTERVAL '1 hour', base_price_at = base_price_at - INTERVAL '1 hour'`)
	if got := edit(7, 9, "btc 80000").text; !strings.HasPrefix(got, "*Це вже є у твоїх алертах*") {
		t.Errorf("same level from another message: %q", got)
	}
	active("72000,80000")
}

func TestIntegrationRepeatedAlertIsNotOfferedForUndo(t *testing.T) {
	a, db, telegram := newCardApp(t)
	ask := func(id int, text string) telegramCall {
		t.Helper()
		calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: id, Message: privateMessageForTest(id, text)})
		if len(calls) != 1 {
			t.Fatalf("%q: %+v", text, calls)
		}
		return calls[0]
	}
	first := ask(1, "btc 70000")
	// Друге натискання тієї самої кнопки одразу після першого показує те саме підтвердження.
	if again := ask(2, "btc 70000"); again.text != first.text || !strings.Contains(again.markup, "alerts_undo_BTC_1") {
		t.Errorf("second press: %+v", again)
	}
	requireSQL(t, db, `UPDATE price_alerts SET created_at = created_at - INTERVAL '1 hour', base_price_at = base_price_at - INTERVAL '1 hour'`)
	repeated := ask(3, "btc 70000")
	if !strings.HasPrefix(repeated.text, "*Це вже є у твоїх алертах*") || strings.Contains(repeated.markup, "alerts_undo") || !strings.Contains(repeated.markup, "alerts_list") {
		t.Errorf("repeated alert: %+v", repeated)
	}
	// Один рівень стоїть давно, другий новий: скасувати можна лише новий.
	tapButtonForTest(t, a, 4, 5, "alerts_both_BTC_70000_54548")
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 1 || !strings.Contains(calls[0].text, "*Готово.") || !strings.Contains(calls[0].markup, `"alerts_undo_BTC_2"`) {
		t.Errorf("one old and one new level: %+v", calls)
	}
}

func TestIntegrationLanguageChoiceOpensSettingsInPlace(t *testing.T) {
	a, _, telegram := newCardApp(t)
	calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 1, Message: privateMessageForTest(1, "/language")})
	if len(calls) != 1 || calls[0].text != "*Обери мову*" || !strings.Contains(calls[0].markup, "• Українська") {
		t.Fatalf("language: %+v", calls)
	}
	tapButtonForTest(t, a, 2, 5, "setlang_en")
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 1 || calls[0].method != "editMessageText" || !strings.HasPrefix(calls[0].text, "*Settings*") ||
		!strings.Contains(calls[0].markup, "Language: English") {
		t.Fatalf("after the choice: %+v", calls)
	}
}

func TestIntegrationIntervalMessageIsACard(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	requireSQL(t, db, `INSERT INTO subscribers (chat_id, interval_minutes, last_sent, language_code, is_subscribed)
		VALUES (5, 360, NOW() - INTERVAL '6 hours', 'ua', TRUE)`)
	tapButtonForTest(t, a, 1, 5, "alerts_set_BTC_65388_59160")
	deliverAllRepliesForTest(t, a)
	telegram.take()
	send := func() telegramCall {
		t.Helper()
		if created := createdForTest(t, a); created != 1 {
			t.Fatalf("%d messages are due", created)
		}
		job, err := a.claimPendingNotificationJob(context.Background())
		if err != nil || job == nil {
			t.Fatalf("job = %v, error = %v", job, err)
		}
		a.processNotificationJob(context.Background(), *job)
		calls := telegram.take()
		if len(calls) != 1 {
			t.Fatalf("scheduled message: %+v", calls)
		}
		return calls[0]
	}
	got := send()
	if got.method != "sendPhoto" || got.photoBytes < 10000 || !strings.Contains(got.text, "Найближчий рівень: BTC ▲ $65 388") ||
		!strings.HasSuffix(got.text, "_Курс кожні 6 год_") || !strings.Contains(got.markup, "digest_menu") {
		t.Errorf("card: %+v", got)
	}

	// Застарілу ціну картка показала б як свіжу, тому лишається текст із попередженням.
	requireSQL(t, db, `UPDATE subscribers SET last_sent = NOW() - INTERVAL '6 hours', cron_claimed_until = NULL`)
	for symbol, entry := range a.priceCache.store {
		entry.UpdatedAt = entry.UpdatedAt.Add(-3 * priceFreshnessLimit)
		a.priceCache.store[symbol] = entry
	}
	if got := send(); got.method != "sendMessage" || !strings.HasPrefix(got.text, "*Ціни на ") || !strings.Contains(got.text, "застаріла") {
		t.Errorf("stale prices: %+v", got)
	}
}
