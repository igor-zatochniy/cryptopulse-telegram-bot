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

	"github.com/pressly/goose/v3"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/storage"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/migrations"
)

const buttonMessageID = 77

func tapButtonForTest(t *testing.T, a *App, updateID int, chatID int64, data string) {
	t.Helper()
	update := orderedCallback(updateID, chatID, data)
	update.CallbackQuery.Message.MessageID = buttonMessageID
	update.CallbackQuery.Message.Date = 1
	processOrderedUpdateForTest(t, a, update)
}

type storedReply struct {
	operation, text, markup string
	messageID               int64
}

func onlyReplyForTest(t *testing.T, db *sql.DB, updateID int) storedReply {
	t.Helper()
	assertTelegramReplyCount(t, db, int64(updateID), 1)
	var reply storedReply
	if err := db.QueryRow(`SELECT operation, message_id, message_text, COALESCE(reply_markup::text, '')
		FROM telegram_replies WHERE source_update_id = $1`, updateID).Scan(&reply.operation, &reply.messageID, &reply.text, &reply.markup); err != nil {
		t.Fatal(err)
	}
	reply.text = plainSpaces(reply.text)
	return reply
}

func newOneTapApp(t *testing.T) (*App, *sql.DB) {
	t.Helper()
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	a.priceAlertsEnabled = true
	setPriceForTest(t, a, "BTCUSDT", 62274)
	setPriceForTest(t, a, uahRateSymbol, 45.74)
	return a, db
}

func setPriceForTest(t *testing.T, a *App, symbol string, price float64) {
	t.Helper()
	at, err := a.beginPriceObservation(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a.priceCache.StoreAt(symbol, price, at)
}

func TestIntegrationStartIsOneMessageWithAlertButtons(t *testing.T) {
	a, db := newOneTapApp(t)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(1, 700, "/start"))
	reply := onlyReplyForTest(t, db, 1)
	if reply.operation != "send_message" || !strings.Contains(reply.text, "BTC зараз $62 274") ||
		!strings.Contains(reply.markup, "alerts_set_BTC_65388_59160") {
		t.Fatalf("start reply: %+v", reply)
	}
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts`)
}

// Поріг дорівнює числу на кнопці, навіть якщо ціна зрушила між показом і натисканням.
func TestIntegrationButtonCreatesAlertAtShownPriceInPlace(t *testing.T) {
	a, db := newOneTapApp(t)
	setPriceForTest(t, a, "BTCUSDT", 62500)
	tapButtonForTest(t, a, 10, 701, "alerts_set_BTC_65388_59160")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts
		WHERE target_price = 65388 AND base_price = 62500 AND change_percent = 4.62 AND status = 'active'`)
	reply := onlyReplyForTest(t, db, 10)
	if reply.operation != "edit_message" || reply.messageID != buttonMessageID {
		t.Fatalf("confirmation is not shown in place: %+v", reply)
	}
	for _, want := range []string{"Готово. Графіки можна закрити", "дійде до *$65 388*", "А якщо ціна піде вниз?"} {
		if !strings.Contains(reply.text, want) {
			t.Errorf("confirmation has no %q: %s", want, reply.text)
		}
	}
	if !strings.Contains(reply.markup, "alerts_both_BTC_65388_59160") || !strings.Contains(reply.markup, "alerts_undo_BTC_1") {
		t.Errorf("confirmation buttons: %s", reply.markup)
	}

	// Повторне натискання показує те саме підтвердження й не створює другого алерта.
	tapButtonForTest(t, a, 11, 701, "alerts_set_BTC_65388_59160")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts`)
	if again := onlyReplyForTest(t, db, 11); again.text != reply.text || again.markup != reply.markup {
		t.Errorf("repeated tap: %+v", again)
	}

	// «Напиши й про…» додає другий рівень до наявного.
	tapButtonForTest(t, a, 12, 701, "alerts_both_BTC_65388_59160")
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	both := onlyReplyForTest(t, db, 12)
	if !strings.Contains(both.text, "дійде до *$65 388* або впаде до *$59 160*") || !strings.Contains(both.markup, "alerts_undo_BTC_1_2") {
		t.Errorf("both confirmation: %+v", both)
	}

	tapButtonForTest(t, a, 13, 999, "alerts_undo_BTC_1_2")
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	tapButtonForTest(t, a, 14, 701, "alerts_undo_BTC_1_2")
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	if undone := onlyReplyForTest(t, db, 14); undone.operation != "edit_message" || !strings.Contains(undone.text, "За цими рівнями більше не стежу") {
		t.Errorf("undo reply: %+v", undone)
	}

	// Скасовані алерти не засмічують список, а один скасований рівень називається в однині.
	tapButtonForTest(t, a, 15, 701, "alerts_set_BTC_65388_59160")
	tapButtonForTest(t, a, 16, 701, "alerts_undo_BTC_3")
	if undone := onlyReplyForTest(t, db, 16); !strings.Contains(undone.text, "За цим рівнем більше не стежу") {
		t.Errorf("single undo reply: %+v", undone)
	}
	tapButtonForTest(t, a, 17, 701, "alerts_list")
	if list := onlyReplyForTest(t, db, 17); !strings.HasPrefix(list.text, "*Поки що жодного алерта*") || strings.Contains(list.markup, "alerts_del_") {
		t.Errorf("list with canceled alerts: %+v", list)
	}
}

func TestIntegrationBothLevelsAreCreatedFromOneUpdate(t *testing.T) {
	a, db := newOneTapApp(t)
	tapButtonForTest(t, a, 20, 702, "alerts_both_BTC_65388_59160")
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE source_update_id = 20 AND status = 'active'`)

	// Один тік закриває верхній рівень, нижній продовжує працювати.
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 65412); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE target_price = 59160 AND status = 'active'`)
}

func TestIntegrationPassedLevelsAreNotCreated(t *testing.T) {
	a, db := newOneTapApp(t)
	setPriceForTest(t, a, "BTCUSDT", 66010)
	tapButtonForTest(t, a, 30, 703, "alerts_set_BTC_65388_59160")
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts`)
	reply := onlyReplyForTest(t, db, 30)
	if !strings.Contains(reply.text, "BTC уже $66 010: рівень $65 388 пройдено") || !strings.Contains(reply.markup, "alerts_set_BTC_69311_62710") {
		t.Fatalf("passed reply: %+v", reply)
	}

	tapButtonForTest(t, a, 31, 703, "alerts_both_BTC_65388_59160")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE target_price = 59160`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts`)
	if reply := onlyReplyForTest(t, db, 31); !strings.Contains(reply.text, "впаде до *$59 160*") || strings.Contains(reply.text, "65 388") {
		t.Fatalf("partial confirmation: %+v", reply)
	}
}

func TestIntegrationButtonAlertsKeepLimitAndFreshness(t *testing.T) {
	a, db := newOneTapApp(t)
	for i := range 9 {
		processAlertCommandForTest(t, a, 40+i, 704, fmt.Sprintf("/alerts BTC +%d", i+1))
	}
	// Місце лише для одного: пару не створюємо наполовину.
	tapButtonForTest(t, a, 50, 704, "alerts_both_BTC_70001_50001")
	assertSQLCount(t, db, 9, `SELECT COUNT(*) FROM price_alerts`)
	if reply := onlyReplyForTest(t, db, 50); !strings.HasPrefix(reply.text, "*Усі 10 місць зайняті*\nЩоб поставити обидва рівні") || strings.Contains(reply.markup, "alerts_swap") {
		t.Fatalf("limit reply: %+v", reply)
	}
	tapButtonForTest(t, a, 51, 704, "alerts_set_BTC_70001_50001")
	assertSQLCount(t, db, 10, `SELECT COUNT(*) FROM price_alerts`)
	// Наявний алерт підтверджується і за повного ліміту.
	tapButtonForTest(t, a, 52, 704, "alerts_set_BTC_70001_50001")
	if reply := onlyReplyForTest(t, db, 52); !strings.Contains(reply.text, "Готово") {
		t.Fatalf("existing alert at the limit: %+v", reply)
	}

	a.priceCache.StoreAt("BTCUSDT", 62274, time.Now().Add(-2*time.Minute))
	tapButtonForTest(t, a, 53, 705, "alerts_set_BTC_65388_59160")
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = 705`)
	if reply := onlyReplyForTest(t, db, 53); !strings.Contains(reply.text, "немає свіжої ціни") || !strings.Contains(reply.markup, "alerts_coin_BTC") {
		t.Fatalf("stale reply: %+v", reply)
	}
}

func TestIntegrationEveryAlertScreenReplacesPreviousOne(t *testing.T) {
	a, db := newOneTapApp(t)
	for i, tc := range []struct{ data, text, markup string }{
		{"alerts_coin_ETH", "ETH зараз", "• ETH"},
		{"alerts_home", "BTC зараз $62 274", "alerts_both_BTC_65388_59160"},
		{"alerts_list", "*Поки що жодного алерта*\n\n*BTC зараз $62 274*", "alerts_set_BTC_65388_59160"},
		// Кнопки повідомлень, надісланих попередньою версією.
		{"alerts_menu", "За яким рівнем стежити?", "alerts_set_BTC_74729_49819"},
		{"alerts_add_BTC_+10", "Готово", "alerts_undo_BTC_1"},
		{"alerts_del_1", "*BTC прибрано. Можна повернути*\n0 з 10 алертів", "alerts_back_1"},
		{"alerts_set_DOGE_2_1", "Не зрозумів рівень", "alerts_coin_BTC"},
		{"alerts_unknown", "Не зрозумів рівень", "alerts_coin_BTC"},
	} {
		tapButtonForTest(t, a, 60+i, 706, tc.data)
		reply := onlyReplyForTest(t, db, 60+i)
		if reply.operation != "edit_message" || !strings.Contains(reply.text, tc.text) || !strings.Contains(reply.markup, tc.markup) {
			t.Errorf("%s: %+v", tc.data, reply)
		}
	}

	a.priceAlertsEnabled = false
	tapButtonForTest(t, a, 70, 706, "alerts_set_BTC_65388_59160")
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	if reply := onlyReplyForTest(t, db, 70); !strings.Contains(reply.text, "вимкнено") {
		t.Errorf("disabled: %+v", reply)
	}

	// Повідомлення, недоступне для редагування, замінюється новим.
	a.priceAlertsEnabled = true
	processOrderedUpdateForTest(t, a, orderedCallback(71, 706, "alerts_home"))
	if reply := onlyReplyForTest(t, db, 71); reply.operation != "send_message" {
		t.Errorf("inaccessible message: %+v", reply)
	}
}

func TestIntegrationTriggeredAlertOffersNextLevels(t *testing.T) {
	a, db := newOneTapApp(t)
	var mu sync.Mutex
	var texts, markups []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			mu.Lock()
			texts, markups = append(texts, plainSpaces(r.FormValue("text"))), append(markups, plainSpaces(r.FormValue("reply_markup")))
			mu.Unlock()
		}
		_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":1,"date":1,"chat":{"id":707,"type":"private"}}}`)
	}))
	defer server.Close()
	a.bot.SetAPIEndpoint(server.URL + "/bot%s/%s")

	tapButtonForTest(t, a, 80, 707, "alerts_both_BTC_65388_59160")
	for _, price := range []float64{65412, 59100} {
		if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", price); n != 1 || err != nil {
			t.Fatalf("trigger at %v: %d, %v", price, n, err)
		}
		deliverAllNotificationsForTest(t, a)
		requireSQL(t, db, `UPDATE notification_jobs SET sent_at = sent_at - INTERVAL '11 minutes'`) // Рівні спрацювали не разом.
	}
	mu.Lock()
	defer mu.Unlock()
	if len(texts) != 2 {
		t.Fatalf("delivered %q", texts)
	}
	for i, want := range []struct{ text, next, back, data string }{
		{"BTC +5%. Дійшов до $65 388", "▲ Далі $68 683", "▼ Відкат $62 141", "alerts_set_BTC_68683_62141"},
		{"BTC −5%. Опустився до $59 160", "▼ Далі $56 145", "▲ Відскок $62 055", "alerts_set_BTC_56145_62055"},
	} {
		if !strings.Contains(texts[i], want.text) || !strings.Contains(texts[i], "₴") {
			t.Errorf("alert %d text: %s", i, texts[i])
		}
		for _, part := range []string{want.next, want.back, want.data} {
			if !strings.Contains(markups[i], part) {
				t.Errorf("alert %d has no %q: %s", i, part, markups[i])
			}
		}
	}
}

func TestIntegrationAlertLevelMigrationKeepsOneActiveTarget(t *testing.T) {
	db := setupIntegrationDB(t)
	ctx := context.Background()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	// Різні відсотки від різних баз могли дати однаковий поріг.
	insert := `INSERT INTO price_alerts (chat_id, source_update_id, symbol, language_code, change_percent, base_price, base_price_at, target_price)
		VALUES (708, $1, 'BTCUSDT', 'ua', $2, $3, NOW(), 110)`
	requireSQL(t, db, insert, 1, 10, 100)
	requireSQL(t, db, insert, 2, 4.76, 105)
	if _, err := storage.ApplyMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := storage.VerifySchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE source_update_id = 1 AND status = 'active'`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE source_update_id = 2 AND status = 'canceled'`)

	// Вставка попередньої версії коду працює з новою схемою.
	requireSQL(t, db, insert+` ON CONFLICT DO NOTHING`, 3, 10, 100)
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts`)

	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	a.priceAlertsEnabled = true
	tapButtonForTest(t, a, 90, 709, "alerts_both_BTC_105_95")
	provider, err = goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 12); err == nil {
		t.Fatal("rollback restored percentage uniqueness over alerts from one update")
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = 709 AND status = 'active'`)
}
