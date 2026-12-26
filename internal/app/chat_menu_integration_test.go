//go:build integration

package app

import (
	"context"
	"strings"
	"testing"
	"time"
)

func takeMenusForTest(telegram *photoTelegram) []chatMenuCall {
	telegram.mu.Lock()
	defer telegram.mu.Unlock()
	menus := telegram.menus
	telegram.menus = nil
	return menus
}

func TestIntegrationMenuFollowsTheChosenLanguage(t *testing.T) {
	a, db, telegram := newCardApp(t)
	for i, tc := range []struct{ data, description string }{
		{"setlang_en", "My alerts"}, {"settings_lang_ru", "Мои алерты"}, {"setlang_ua", "Мої алерти"},
	} {
		tapButtonForTest(t, a, 1+i, 5, tc.data)
		menus := takeMenusForTest(telegram)
		if len(menus) != 1 || !strings.Contains(menus[0].scope, `"type":"chat"`) || !strings.Contains(menus[0].scope, `"chat_id":5`) ||
			!strings.Contains(menus[0].commands, tc.description) || !strings.Contains(menus[0].commands, "invite") {
			t.Fatalf("%s: %+v", tc.data, menus)
		}
	}
	// Та сама мова й інші налаштування меню не чіпають.
	tapButtonForTest(t, a, 10, 5, "setlang_ua")
	tapButtonForTest(t, a, 11, 5, "settings_quiet_on")
	if menus := takeMenusForTest(telegram); len(menus) != 0 {
		t.Fatalf("unchanged menu was sent again: %+v", menus)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 5 AND menu_version = $1`, chatMenuVersion("ua"))
}

func TestIntegrationOutdatedMenusCatchUp(t *testing.T) {
	a, db, telegram := newCardApp(t)
	for i, lang := range []string{"ua", "en", "ru"} {
		insertSubscriber(t, db, int64(10+i), true, 60, lang, time.Now())
	}
	requireSQL(t, db, `UPDATE subscribers SET menu_version = $1 WHERE chat_id = 11`, chatMenuVersion("en"))

	telegram.reject = func(method string) string {
		if method == "setMyCommands" {
			return `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
		}
		return ""
	}
	a.syncChatMenus(context.Background(), 0)
	if menus := takeMenusForTest(telegram); len(menus) != 1 {
		t.Fatalf("an outage did not stop the batch: %+v", menus)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM subscribers WHERE menu_version IS NULL`)

	telegram.reject = nil
	a.syncChatMenus(context.Background(), 0)
	if menus := takeMenusForTest(telegram); len(menus) != 2 {
		t.Fatalf("catch up: %+v", menus)
	}
	a.syncChatMenus(context.Background(), 0)
	if menus := takeMenusForTest(telegram); len(menus) != 0 {
		t.Fatalf("fresh menus were sent again: %+v", menus)
	}

	// Чат, який заблокував бота, не перевіряємо щохвилини.
	requireSQL(t, db, `UPDATE subscribers SET menu_version = NULL WHERE chat_id = 10`)
	telegram.reject = func(string) string {
		return `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	}
	a.syncChatMenus(context.Background(), 0)
	a.syncChatMenus(context.Background(), 0)
	if menus := takeMenusForTest(telegram); len(menus) != 1 {
		t.Fatalf("blocked chat: %+v", menus)
	}
}

func TestIntegrationUpgradedGroupGetsItsMenuAgain(t *testing.T) {
	a, db, telegram := newCardApp(t)
	insertSubscriber(t, db, oldGroupID, true, 60, "en", time.Now())
	a.syncChatMenus(context.Background(), 0)
	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(1))
	takeMenusForTest(telegram)
	a.syncChatMenus(context.Background(), 0)
	if menus := takeMenusForTest(telegram); len(menus) != 1 || !strings.Contains(menus[0].commands, "My alerts") {
		t.Fatalf("supergroup menu: %+v", menus)
	}
}
