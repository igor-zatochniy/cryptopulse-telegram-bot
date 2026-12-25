//go:build integration

package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func tapAndReadForTest(t *testing.T, a *App, updateID int, chatID int64, data string) storedReply {
	t.Helper()
	tapButtonForTest(t, a, updateID, chatID, data)
	return onlyReplyForTest(t, a.db, updateID)
}

func TestIntegrationMyAlertsStartFromTheNearestLevel(t *testing.T) {
	a, _ := newOneTapApp(t)
	setPriceForTest(t, a, "ETHUSDT", 1752)
	tapButtonForTest(t, a, 1, 720, "alerts_set_BTC_74729_49819")
	tapButtonForTest(t, a, 2, 720, "alerts_set_ETH_1664_1840")
	processAlertCommandForTest(t, a, 3, 720, "/alerts")
	reply := onlyReplyForTest(t, a.db, 3)
	want := "*Найближче до рівня ETH*\n2 з 10 алертів\n\nETH ▼ $1 664 · ще 5%\nBTC ▲ $74 729 · ще 20%\n\n🕒 _Дані станом на"
	if reply.operation != "send_message" || !strings.HasPrefix(reply.text, want) {
		t.Errorf("list:\n%s\nwant prefix:\n%s", reply.text, want)
	}
	if strings.Index(reply.markup, "alerts_del_2") > strings.Index(reply.markup, "alerts_del_1") || !strings.Contains(reply.markup, `"✕ ETH"`) {
		t.Errorf("buttons: %s", reply.markup)
	}

	// Два рівні однієї монети розрізняємо за ціною.
	tapButtonForTest(t, a, 4, 720, "alerts_set_BTC_59160_65388")
	if reply := tapAndReadForTest(t, a, 5, 720, "alerts_list"); !strings.Contains(plainSpaces(reply.markup), "✕ BTC $59 160") ||
		!strings.Contains(plainSpaces(reply.markup), "✕ BTC $74 729") || !strings.Contains(reply.text, "3 з 10 алертів") {
		t.Errorf("two levels: %+v", reply)
	}
}

func TestIntegrationRemovedAlertCanBePutBack(t *testing.T) {
	a, db := newOneTapApp(t)
	tapButtonForTest(t, a, 1, 721, "alerts_both_BTC_65388_59160")
	// Час створення в минулому показує, що повернення починає спостереження заново.
	requireSQL(t, db, `UPDATE price_alerts SET created_at = NOW() - INTERVAL '1 day'`)

	removed := tapAndReadForTest(t, a, 2, 721, "alerts_del_1")
	if !strings.Contains(removed.text, "*BTC $65 388 прибрано. Можна повернути*\n1 з 10 алертів") ||
		!strings.Contains(removed.text, "BTC ▲ $65 388 · прибрано") || !strings.Contains(removed.markup, "alerts_back_1") {
		t.Errorf("removed: %+v", removed)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	if again := tapAndReadForTest(t, a, 3, 721, "alerts_del_1"); again.text != removed.text || again.markup != removed.markup {
		t.Errorf("second tap: %+v", again)
	}

	// Чужий чат не бачить і не повертає алерт.
	if foreign := tapAndReadForTest(t, a, 4, 999, "alerts_back_1"); !strings.Contains(foreign.text, "активного алерта в цьому чаті немає") {
		t.Errorf("foreign chat: %+v", foreign)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)

	restored := tapAndReadForTest(t, a, 5, 721, "alerts_back_1")
	if !strings.Contains(restored.text, "*BTC $65 388 повернуто. Стежу далі*\n2 з 10 алертів") || !strings.Contains(restored.markup, "alerts_del_1") {
		t.Errorf("restored: %+v", restored)
	}
	if again := tapAndReadForTest(t, a, 6, 721, "alerts_back_1"); again.text != restored.text {
		t.Errorf("second restore: %+v", again)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE id = 1 AND status = 'active'
		AND target_price = 65388 AND base_price = 62274 AND created_at > NOW() - INTERVAL '1 minute'`)

	// Наступне оновлення екрана вже не показує прибраний алерт.
	tapButtonForTest(t, a, 7, 721, "alerts_del_1")
	if list := tapAndReadForTest(t, a, 8, 721, "alerts_list"); strings.Contains(list.text, "прибрано") || strings.Contains(list.markup, "alerts_back_") {
		t.Errorf("refreshed list: %+v", list)
	}
}

func TestIntegrationRestoredAlertIgnoresPricesSeenWhileRemoved(t *testing.T) {
	a, db := newOneTapApp(t)
	ctx := context.Background()
	tapButtonForTest(t, a, 1, 722, "alerts_set_BTC_65388_59160")

	// Перетин збережено, але алерт прибрали раніше, ніж його обробили; потім ціна повернулася.
	startedAt, err := a.beginPriceObservation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.persistObservedMarketPrice(ctx, "BTCUSDT", 66010, startedAt); err != nil {
		t.Fatal(err)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alert_crossings`)
	tapButtonForTest(t, a, 2, 722, "alerts_del_1")
	setPriceForTest(t, a, "BTCUSDT", 62300)
	tapButtonForTest(t, a, 3, 722, "alerts_back_1")
	if n, err := a.processPriceAlertCrossings(ctx); n != 0 || err != nil {
		t.Fatalf("old crossing fired the restored alert: %d, %v", n, err)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 65400); n != 1 || err != nil {
		t.Fatalf("restored alert does not work: %d, %v", n, err)
	}

	// Алерт, який уже спрацював і чекає доставки, можна зупинити, але не повернути.
	if list := tapAndReadForTest(t, a, 4, 722, "alerts_list"); !strings.Contains(list.text, "спрацював, надсилаю") {
		t.Errorf("fired alert: %+v", list)
	}
	if stopped := tapAndReadForTest(t, a, 5, 722, "alerts_del_1"); !strings.Contains(stopped.text, "Алерт скасовано.") || strings.Contains(stopped.markup, "alerts_back_") {
		t.Errorf("stopped delivery: %+v", stopped)
	}
	tapButtonForTest(t, a, 6, 722, "alerts_back_1")
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
}

func TestIntegrationRestoreExplainsWhatPreventsIt(t *testing.T) {
	a, db := newOneTapApp(t)
	tapButtonForTest(t, a, 1, 723, "alerts_set_BTC_65388_59160")
	tapButtonForTest(t, a, 2, 723, "alerts_del_1")

	entry, _ := a.priceCache.Load("BTCUSDT")
	a.priceCache.StoreAt("BTCUSDT", 62274, entry.UpdatedAt.Add(-2*time.Minute))
	if stale := tapAndReadForTest(t, a, 3, 723, "alerts_back_1"); !strings.Contains(stale.text, "немає свіжої ціни") || !strings.Contains(stale.markup, "alerts_back_1") {
		t.Errorf("stale: %+v", stale)
	}

	setPriceForTest(t, a, "BTCUSDT", 66010)
	if passed := tapAndReadForTest(t, a, 4, 723, "alerts_back_1"); !strings.Contains(passed.text, "BTC уже $66 010: рівень $65 388 пройдено") {
		t.Errorf("passed: %+v", passed)
	}

	setPriceForTest(t, a, "BTCUSDT", 62274)
	for i := range maxActivePriceAlerts {
		processAlertCommandForTest(t, a, 10+i, 723, fmt.Sprintf("/alerts ETH +%d", i+1))
	}
	if limit := tapAndReadForTest(t, a, 30, 723, "alerts_back_1"); !strings.Contains(limit.text, "Ліміт: 10") || !strings.Contains(limit.markup, "alerts_back_1") {
		t.Errorf("limit: %+v", limit)
	}
	assertSQLCount(t, db, int(maxActivePriceAlerts), `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)

	// Той самий рівень уже поставили заново.
	tapButtonForTest(t, a, 31, 723, "alerts_del_2")
	tapButtonForTest(t, a, 32, 723, "alerts_set_BTC_65388_59160")
	tapButtonForTest(t, a, 33, 723, "alerts_del_3")
	if same := tapAndReadForTest(t, a, 34, 723, "alerts_back_1"); !strings.Contains(same.text, "Такий алерт уже працює") || strings.Contains(same.text, "прибрано") {
		t.Errorf("same level: %+v", same)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND target_price = 65388`)

	a.priceAlertsEnabled = false
	if disabled := tapAndReadForTest(t, a, 35, 723, "alerts_back_1"); !strings.Contains(disabled.text, "вимкнено") {
		t.Errorf("disabled: %+v", disabled)
	}
	for _, data := range []string{"alerts_back_0", "alerts_back_x", "alerts_del_-1"} {
		a.priceAlertsEnabled = true
		if invalid := tapAndReadForTest(t, a, 36+len(data)+int(data[len(data)-1]), 724, data); !strings.Contains(invalid.text, "активного алерта в цьому чаті немає") {
			t.Errorf("%s: %+v", data, invalid)
		}
	}
}
