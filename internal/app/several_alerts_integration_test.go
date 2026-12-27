//go:build integration

package app

import (
	"fmt"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func newSeveralApp(t *testing.T) (ask func(text string) telegramCall, count func(want int, condition string)) {
	t.Helper()
	a, db, telegram := newCardApp(t)
	for symbol, price := range map[string]float64{"ETHUSDT": 1700, "SOLUSDT": 60, "BNBUSDT": 500} {
		setPriceForTest(t, a, symbol, price)
	}
	id := 1000
	ask = func(text string) telegramCall {
		t.Helper()
		id++
		calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: id, Message: privateMessageForTest(id, text)})
		if len(calls) != 1 {
			t.Fatalf("%q: %+v", text, calls)
		}
		return calls[0]
	}
	count = func(want int, condition string) {
		t.Helper()
		assertSQLCount(t, db, want, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND `+condition)
	}
	return ask, count
}

func TestIntegrationSeveralAlertsInOneMessage(t *testing.T) {
	ask, count := newSeveralApp(t)
	reply := ask("btc 70000, eth 1500 sol +10%")
	if reply.method != "sendPhoto" || !strings.HasPrefix(reply.text, "*Готово. Графіки можна закрити*\n\nНапишу, щойно ціна дійде") || !strings.Contains(reply.markup, "alerts_undo_BTC_1_2_3") {
		t.Fatalf("created: %+v", reply)
	}
	count(3, `(symbol, target_price) IN (('BTCUSDT', 70000), ('ETHUSDT', 1500), ('SOLUSDT', 66))`)

	// Те, що не вийшло, не заважає решті.
	reply = ask("bnb 550, eth 900000, doge 0.5")
	for _, want := range []string{"Готово", "ETH $900 000: надто далеко від ціни.", "DOGE поки не відстежую."} {
		if !strings.Contains(reply.text, want) {
			t.Errorf("no %q in %q", want, reply.text)
		}
	}
	count(4, "TRUE")

	// Два рівні однієї монети з різних боків мають звичне підтвердження.
	if reply = ask("sol ±20%"); !strings.Contains(reply.text, "Напишу, коли SOL дійде до *$72.00* або впаде до *$48.00*.") {
		t.Errorf("both sides: %q", reply.text)
	}
	count(6, "TRUE")

	if reply = ask("btc 5000000, eth 900000"); !strings.HasPrefix(reply.text, "*До $5 000 000 дуже далеко*") {
		t.Errorf("all far: %q", reply.text)
	}
	if reply = ask("btc +5000%, eth +5000%"); !strings.Contains(reply.text, "BTC +5000%: надто далеко від ціни.\nETH +5000%: надто далеко від ціни.") {
		t.Errorf("all percentages far: %q", reply.text)
	}

	// Повтор нічого не створює й не пропонує скасувати старе одразу лише для алертів, які стоять давно.
	count(6, "TRUE")
	if reply = ask("btc 3 млн і 3.2 млн грн"); !strings.Contains(reply.text, "Готово") {
		t.Errorf("hryvnias: %q", reply.text)
	}
	count(8, "TRUE")
	// Вільних місць два: третій рівень не вміщується, і про це сказано.
	if reply = ask("bnb 600, bnb 610, bnb 620"); !strings.Contains(reply.text, "BNB $620.00: вільних місць більше немає.") {
		t.Errorf("limit: %q", reply.text)
	}
	count(10, "TRUE")
	if reply = ask("bnb 630, bnb 640"); !strings.Contains(reply.text, "Усі 10 місць зайняті") {
		t.Errorf("full: %q", reply.text)
	}
}

func TestIntegrationEditedSeveralAlertsReplaceThePreviousOnes(t *testing.T) {
	a, db, telegram := newCardApp(t)
	setPriceForTest(t, a, "ETHUSDT", 1700)
	answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 1, Message: privateMessageForTest(9, "btc 70000, eth 1500")})
	calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: 2, EditedMessage: privateMessageForTest(9, "btc 71000, eth 1400")})
	if len(calls) != 1 || !strings.Contains(calls[0].text, "Попередній рівень із цього повідомлення прибрано.") {
		t.Fatalf("edited: %+v", calls)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND target_price IN (71000, 1400)`)
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
}

func TestIntegrationKeywordsAndStop(t *testing.T) {
	a, db, telegram := newCardApp(t)
	id := 0
	ask := func(text, stored, want string) {
		t.Helper()
		id++
		calls := answersForTest(t, a, telegram, tgbotapi.Update{UpdateID: id, Message: privateMessageForTest(id, text)})
		if len(calls) != 1 || !strings.Contains(calls[0].text, want) {
			t.Errorf("%q: %+v, want %q", text, calls, want)
		}
		// У черзі лишається тільки суть прохання.
		assertSQLCount(t, db, 1, fmt.Sprintf(`SELECT COUNT(*) FROM telegram_updates WHERE update_id = %d AND payload->'message'->>'text' = $1`, id), stored)
	}
	ask("який зараз курс?", "курс", "Написати, коли BTC зрушить на 5%?")
	ask("не пиши мені більше", "стоп", "*Я нічого не надсилаю*")
	ask("btc 70000", "btc 70000", "Готово")
	ask("мої алерти", "алерти", "1 з 10 алертів")
	ask("СТОП", "стоп", "*Щоб я не писав, прибери алерти*")
	ask("/subscribe", "/subscribe", "Зведення щодня о 09:00")
	ask("стоп btc", "алерти", "1 з 10 алертів")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE is_subscribed`)
	ask("/stop", "/stop", "*Розсилку вимкнено*\nЦінові алерти працюють далі.")
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM subscribers WHERE is_subscribed`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	ask("передзвони мені завтра", "?", "Напиши монету й ціну")

	// У групі /stop без @імені міг бути для іншого бота.
	group := commandUpdateWithID(500, -5, "/stop")
	processOrderedUpdateForTest(t, a, group)
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 0 {
		t.Errorf("group /stop: %+v", calls)
	}
}
