//go:build integration

package app

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func newInviteApp(t *testing.T) (*App, *sql.DB, *photoTelegram) {
	t.Helper()
	a, db, telegram := newCardApp(t)
	a.bot.Self = tgbotapi.User{UserName: "btc_eth_usdt_bot"}
	return a, db, telegram
}

// sendCommandForTest виконує команду з аргументами й повертає всі надіслані після неї повідомлення.
func sendCommandForTest(t *testing.T, a *App, telegram *photoTelegram, id int, chatID int64, text string) []telegramCall {
	t.Helper()
	processAlertCommandForTest(t, a, id, chatID, text)
	deliverAllRepliesForTest(t, a)
	return telegram.take()
}

func inviteCodeForTest(t *testing.T, a *App, telegram *photoTelegram, id int, chatID int64) string {
	t.Helper()
	calls := sendCommandForTest(t, a, telegram, id, chatID, "/invite")
	if len(calls) != 1 || calls[0].method != "sendPhoto" {
		t.Fatalf("invite: %+v", calls)
	}
	_, code, ok := strings.Cut(calls[0].text, "https://t.me/btc_eth_usdt_bot?start=")
	if !ok || !strings.Contains(calls[0].markup, "https://t.me/share/url?") {
		t.Fatalf("invite has no link: %+v", calls[0])
	}
	return strings.TrimSuffix(code, "`")
}

func assertPlacesForTest(t *testing.T, db *sql.DB, chatID int64, want int) {
	t.Helper()
	stats, err := loadInviteStats(context.Background(), db, chatID)
	if err != nil || stats.places() != want {
		t.Fatalf("chat %d has %d places, %v; want %d", chatID, stats.places(), err, want)
	}
}

func TestIntegrationInviteGivesPlacesToBoth(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	sendCommandForTest(t, a, telegram, 1, 100, "/start")
	insertSubscriber(t, db, 100, false, 60, "ru", time.Now())
	code := inviteCodeForTest(t, a, telegram, 2, 100)
	if again := inviteCodeForTest(t, a, telegram, 3, 100); again != code || !strings.HasPrefix(code, "ref_") || strings.Contains(code, "100") {
		t.Fatalf("codes %q and %q", code, again)
	}

	gift := sendCommandForTest(t, a, telegram, 4, 200, "/start "+code)
	if len(gift) != 1 || !strings.HasPrefix(gift[0].text, "*Друг подарував тобі 5 місць*\nМожна стежити за 15 рівнями замість 10.") {
		t.Fatalf("friend start: %+v", gift)
	}
	assertPlacesForTest(t, db, 200, 15)
	assertPlacesForTest(t, db, 100, 10)

	// Місця тому, хто запросив, додає лише перший алерт друга.
	first := sendCommandForTest(t, a, telegram, 5, 200, "/alerts BTC +5")
	if len(first) != 2 || !strings.HasPrefix(first[1].text, "*Готово.") || first[0].text != "*Друг поставил первый алерт*\nДобавил тебе 5 мест: теперь их 15." ||
		!strings.Contains(first[0].markup, "invite_menu") {
		t.Fatalf("first alert: %+v", first)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_replies WHERE source_update_id = 5 AND chat_id = 100`)
	assertPlacesForTest(t, db, 100, 15)
	if second := sendCommandForTest(t, a, telegram, 6, 200, "/alerts BTC +6"); len(second) != 1 {
		t.Fatalf("second alert notified again: %+v", second)
	}
	if mine := sendCommandForTest(t, a, telegram, 7, 200, "/alerts"); !strings.Contains(mine[0].text, "2 з 15 алертів") {
		t.Errorf("friend's list: %s", mine[0].text)
	}
}

func TestIntegrationInviteCountsOnlyNewPeople(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	code := inviteCodeForTest(t, a, telegram, 1, 100)
	sendCommandForTest(t, a, telegram, 2, 100, "/start")
	for i, tc := range []struct {
		name    string
		chatID  int64
		command string
		before  string
		want    string
	}{
		{"own link", 100, "/start " + code, "", "Подарунок діє лише для нових користувачів."},
		{"known person", 300, "/start " + code, "/start", "Подарунок діє лише для нових користувачів."},
		{"unknown code", 400, "/start ref_aaaaaaaaaa", "", "*Написати, коли BTC"},
		{"group", -500, "/start " + code, "", "*Написати, коли BTC"},
	} {
		if tc.before != "" {
			sendCommandForTest(t, a, telegram, 10+i*3, tc.chatID, tc.before)
		}
		calls := sendCommandForTest(t, a, telegram, 11+i*3, tc.chatID, tc.command)
		if len(calls) != 1 || !strings.HasPrefix(calls[0].text, tc.want) {
			t.Errorf("%s: %+v", tc.name, calls)
		}
		if calls := sendCommandForTest(t, a, telegram, 12+i*3, tc.chatID, "/alerts BTC +5"); len(calls) != 1 {
			t.Errorf("%s: alert notified somebody: %+v", tc.name, calls)
		}
		assertPlacesForTest(t, db, tc.chatID, 10)
	}
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM chat_sources WHERE invited_by IS NOT NULL OR chat_id < 0`)
}

func TestIntegrationPlacesHaveAMaximum(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	code := inviteCodeForTest(t, a, telegram, 1, 100)
	for i := range 6 {
		friend := int64(200 + i)
		sendCommandForTest(t, a, telegram, 10+2*i, friend, "/start "+code)
		calls := sendCommandForTest(t, a, telegram, 11+2*i, friend, "/alerts BTC +5")
		if told := len(calls) == 2; told != (i < 4) {
			t.Errorf("friend %d: %d messages", i+1, len(calls))
		}
	}
	assertPlacesForTest(t, db, 100, 30)
	invite := sendCommandForTest(t, a, telegram, 50, 100, "/invite")
	if !strings.Contains(invite[0].text, "У тебе вже максимум, 30 місць.") || !strings.Contains(invite[0].text, "Друзів з алертом: 6. Твоїх місць: 30 з 30.") {
		t.Errorf("invite at the maximum: %s", invite[0].text)
	}

	for i := range 30 {
		sendCommandForTest(t, a, telegram, 100+i, 100, fmt.Sprintf("/alerts BTC +%d", i+1))
	}
	assertSQLCount(t, db, 30, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = 100`)
	list := sendCommandForTest(t, a, telegram, 140, 100, "/alerts")
	if len(list) != 1 || list[0].method != "sendPhoto" || !strings.Contains(list[0].text, "30 з 30 алертів\nНа картинці 12 найближчих") || strings.Count(list[0].markup, "alerts_del_") != 30 {
		t.Errorf("full list: %+v", list)
	}
	full := sendCommandForTest(t, a, telegram, 141, 100, "/alerts BTC +50")
	if !strings.HasPrefix(full[0].text, "*Усі 30 місць зайняті*") || strings.Contains(full[0].markup, "invite_menu") {
		t.Errorf("no more places to offer: %+v", full)
	}
}

func TestIntegrationFullListOffersToSwapTheFarthestAlert(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	setPriceForTest(t, a, "SOLUSDT", 100)
	sendCommandForTest(t, a, telegram, 1, 5, "/alerts SOL +80")
	for i := range 9 {
		sendCommandForTest(t, a, telegram, 2+i, 5, fmt.Sprintf("/alerts BTC +%d", i+1))
	}
	full := sendCommandForTest(t, a, telegram, 20, 5, "/alerts BTC 70000")
	want := "*Усі 10 місць зайняті*\nПрибери один алерт, і я одразу поставлю BTC ▲ $70 000. Ось найдальші від ціни:"
	if len(full) != 1 || full[0].text != want || !strings.Contains(full[0].markup, `"✕ SOL ▲ $180.00 · ще 80%"`) ||
		strings.Count(full[0].markup, "alerts_swap_") != 3 || !strings.Contains(full[0].markup, `"+5 місць: поклич друга"`) {
		t.Fatalf("full: %+v", full)
	}
	percent := sendCommandForTest(t, a, telegram, 21, 5, "/alerts BTC -20")
	if !strings.Contains(percent[0].markup, "alerts_swap_1_BTC_49819_74729") {
		t.Fatalf("percent alert at the limit: %+v", percent)
	}

	tap := func(id int, data string) telegramCall {
		t.Helper()
		tapButtonForTest(t, a, id, 5, data)
		deliverAllRepliesForTest(t, a)
		calls := telegram.take()
		if len(calls) != 1 {
			t.Fatalf("%s: %+v", data, calls)
		}
		return calls[0]
	}
	// Рівень, який ціна вже пройшла, не забирає місце старого алерта.
	if got := tap(30, "alerts_swap_1_BTC_60000_50000"); !strings.Contains(got.text, "пройдено") {
		t.Errorf("passed: %+v", got)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE id = 1 AND status = 'active'`)
	if got := tap(31, "alerts_swap_1_BTC_70000_54548"); !strings.Contains(got.text, "Готово.") || !strings.Contains(got.text, "*$70 000*") {
		t.Errorf("swap: %+v", got)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE id = 1 AND status = 'canceled'`)
	assertSQLCount(t, db, 10, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	// Повторне натискання нічого не псує, а чужий алерт місця не звільняє.
	tap(32, "alerts_swap_1_BTC_70000_54548")
	sendCommandForTest(t, a, telegram, 33, 6, "/alerts BTC +5")
	if got := tap(34, "alerts_swap_12_BTC_71000_53000"); !strings.HasPrefix(got.text, "*Усі 10 місць зайняті*") {
		t.Errorf("foreign alert: %+v", got)
	}
	assertSQLCount(t, db, 10, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND chat_id = 5`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND chat_id = 6`)
}

func TestIntegrationStartLabelsMakeTheOwnerReport(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	setPriceForTest(t, a, "ETHUSDT", 1752)
	a.ownerChatID = 900
	requireSQL(t, db, `INSERT INTO chat_sources (chat_id) VALUES (900)`)
	if calls := sendCommandForTest(t, a, telegram, 1, 901, "/stats"); len(calls) != 1 || !strings.HasPrefix(calls[0].text, "*Такої команди немає*") {
		t.Fatalf("stranger got the report: %+v", calls)
	}
	eth := sendCommandForTest(t, a, telegram, 2, 10, "/start Site_ETH")
	if len(eth) != 1 || !strings.Contains(eth[0].text, "Або напиши свій: `eth 1900`") {
		t.Fatalf("label with a coin: %+v", eth)
	}
	sendCommandForTest(t, a, telegram, 3, 10, "/alerts ETH +5")
	sendCommandForTest(t, a, telegram, 4, 10, "/start ads1") // перша мітка лишається
	sendCommandForTest(t, a, telegram, 5, 11, "/start ads1")
	sendCommandForTest(t, a, telegram, 6, 12, "/start "+strings.Repeat("a", 40))
	sendCommandForTest(t, a, telegram, 7, 13, "/start ads1")
	requireSQL(t, db, `UPDATE chat_sources SET started_at = NOW() - INTERVAL '8 days' WHERE chat_id = 13`)

	report := sendCommandForTest(t, a, telegram, 8, 900, "/stats")
	if len(report) != 1 {
		t.Fatalf("report: %+v", report)
	}
	for _, line := range []string{
		"Відкрили бота: 4. Поставили алерт: 1 (25%).", "мітка          старт  алерт  зараз", "ads1               2      0      0",
		"site_eth           1      1      1", "без мітки          1      0      0", "Прийшли до початку обліку: 1.", "`https://t.me/btc_eth_usdt_bot?start=ads1`",
	} {
		if !strings.Contains(report[0].text, line) {
			t.Errorf("no %q in:\n%s", line, report[0].text)
		}
	}
	tapButtonForTest(t, a, 9, 900, "stats_7")
	deliverAllRepliesForTest(t, a)
	if week := telegram.take(); len(week) != 1 || !strings.Contains(week[0].text, "Відкрили бота: 3.") || !strings.Contains(week[0].markup, "• 7 днів") {
		t.Errorf("week: %+v", week)
	}
	tapButtonForTest(t, a, 20, 901, "stats_7")
	tapButtonForTest(t, a, 21, 900, "stats_5")
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 0 {
		t.Errorf("unexpected reports: %+v", calls)
	}
}

func TestIntegrationInviteInGroupExplainsWhereItWorks(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	if calls := sendCommandForTest(t, a, telegram, 1, -5, "/invite"); len(calls) != 1 || !strings.Contains(calls[0].text, "в особистому чаті") {
		t.Fatalf("group invite: %+v", calls)
	}
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM invite_links`)
}

func TestIntegrationFirstStartUsesTelegramLanguage(t *testing.T) {
	a, db, telegram := newInviteApp(t)
	id := 0
	start := func(chatID int64, languageCode, text string) string {
		t.Helper()
		id++
		update := commandUpdateWithID(id, chatID, "/start")
		update.Message.Text = text
		update.Message.From = &tgbotapi.User{ID: 1, LanguageCode: languageCode}
		processOrderedUpdateForTest(t, a, update)
		deliverAllRepliesForTest(t, a)
		calls := telegram.take()
		if len(calls) != 1 {
			t.Fatalf("/start in %d: %+v", chatID, calls)
		}
		return calls[0].text
	}
	const ua, en, ru = "Написати, коли BTC зрушить на 5%?", "Want a message when BTC moves by 5%?", "Написать, когда BTC сдвинется на 5%?"

	// Той, хто користувався ботом до цього, і той, хто вже вибрав мову, лишаються зі своєю.
	if _, err := db.Exec(`INSERT INTO chat_sources (chat_id) VALUES (20)`); err != nil {
		t.Fatal(err)
	}
	insertSubscriber(t, db, 21, false, 60, "ru", time.Now())
	for _, tc := range []struct {
		name, code string
		chatID     int64
		want       string
		rows       int
	}{
		{"English", "en-US", 10, en, 1},
		{"Russian", "ru", 11, ru, 1},
		{"Ukrainian", "uk", 12, ua, 0},
		{"another language", "de", 13, ua, 0},
		{"unknown language", "", 14, ua, 0},
		{"known person", "en", 20, ua, 0},
		{"language is already chosen", "en", 21, ru, 1},
		{"group", "en", -30, ua, 0},
		{"the phone language has changed", "ru", 10, en, 1},
	} {
		if got := start(tc.chatID, tc.code, "/start"); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		assertSQLCount(t, db, tc.rows, `SELECT COUNT(*) FROM subscribers WHERE chat_id = $1 AND NOT is_subscribed`, tc.chatID)
	}

	// Запрошення, кнопки й повідомлення тому, хто запросив, — тією ж мовою, а алерт пам'ятає її до спрацювання.
	code := inviteCodeForTest(t, a, telegram, 100, 10)
	id = 100
	if got := start(15, "en", "/start "+code); !strings.HasPrefix(got, "*") || !strings.Contains(got, en) || strings.Contains(got, "місць") {
		t.Errorf("gifted: %q", got)
	}
	tapButtonForTest(t, a, 200, 15, "alerts_both_BTC_65388_59160")
	for chatID, want := range map[int64]string{15: apptelegram.DigestText("en", "offer"), 10: apptelegram.InviteText("en", "earned")} {
		assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_replies WHERE source_update_id = 200 AND chat_id = $1
			AND strpos(message_text, $2) > 0`, chatID, want)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = 15 AND language_code = 'en'`)
}
