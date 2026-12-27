//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// writeToBotForTest проходить увесь шлях: webhook, черга, обробка й відправлення відповіді.
func writeToBotForTest(t *testing.T, a *App, telegram *photoTelegram, id int, chatID int64, chatType, text string) []telegramCall {
	t.Helper()
	payload, err := json.Marshal(tgbotapi.Update{UpdateID: id, Message: &tgbotapi.Message{
		MessageID: id, Date: 1, Text: text, From: &tgbotapi.User{ID: 5, FirstName: "Ivan"},
		Chat: &tgbotapi.Chat{ID: chatID, Type: chatType, FirstName: "Ivan"},
	}})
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

func TestIntegrationPlainTextSetsAlerts(t *testing.T) {
	a, db, telegram := newCardApp(t) // BTC 62274, гривня 45.74
	for i, tc := range []struct {
		text, method, reply, markup string
		alerts                      int
		target                      float64
	}{
		{"btc 70к", "sendPhoto", "*Готово.", "alerts_both_BTC_70000_54548", 1, 70000},
		{"btc 70 000$", "sendPhoto", "*Готово.", "alerts_undo_BTC_1", 1, 70000}, // такий рівень уже є
		{"биток упадёт на 5%", "sendPhoto", "*Готово.", "alerts_undo_BTC_2", 2, 59160.3},
		{"55000", "sendPhoto", "*Готово.", "alerts_undo_BTC_3", 3, 55000},
		{"btc 2.287.100 грн", "sendPhoto", "*Готово.", "alerts_undo_BTC_4", 3, 0}, // 50 000 $ за курсом НБУ
		{"btc 5", "sendPhoto", "*До $5.00 дуже далеко*", "alerts_set_BTC_65388_59160", 4, 0},
		{"а біток?", "sendPhoto", "*За яким рівнем стежити?*", "alerts_set_BTC_65388_59160", 4, 0},
		{"привіт", "sendMessage", "*Напиши монету й ціну*", "alerts_coin_BTC", 4, 0},
	} {
		calls := writeToBotForTest(t, a, telegram, 100+i, 5, "private", tc.text)
		if len(calls) != 1 || calls[0].method != tc.method || !strings.HasPrefix(calls[0].text, tc.reply) || !strings.Contains(calls[0].markup, tc.markup) {
			t.Fatalf("%q: %+v", tc.text, calls)
		}
		if tc.text == "btc 2.287.100 грн" {
			if !strings.Contains(calls[0].text, "*$50 002*") || !strings.Contains(calls[0].text, "2 287 100 ₴ за курсом НБУ 45.74 ₴ — це $50 002.\nНапишу") {
				t.Errorf("hryvnia level: %s", calls[0].text)
			}
			assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE target_price = 50002`)
			continue
		}
		assertSQLCount(t, db, tc.alerts, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = 5 AND status = 'active'`)
		if tc.target > 0 {
			assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE target_price BETWEEN $1::float8 - 0.01 AND $1::float8 + 0.01`, tc.target)
		}
	}
	// Стороннього тексту й імені в базі немає.
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM telegram_updates WHERE payload::text LIKE '%Ivan%' OR payload::text LIKE '%привіт%'`)
}

func TestIntegrationGroupsUseCommandsOnly(t *testing.T) {
	a, db, telegram := newCardApp(t)
	if calls := writeToBotForTest(t, a, telegram, 1, -5, "supergroup", "btc 70000"); calls != nil {
		t.Fatalf("group text got a reply: %+v", calls)
	}
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM telegram_updates`)
	for i, tc := range []struct {
		command string
		alerts  int
	}{{"/alerts BTC 70000", 1}, {"/alerts BTC +5", 2}, {"/alerts BTC soon", 2}, {"/alerts BTC 5000%", 2}} {
		processAlertCommandForTest(t, a, 10+i, -5, tc.command)
		assertSQLCount(t, db, tc.alerts, `SELECT COUNT(*) FROM price_alerts WHERE chat_id = -5`)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE target_price = 70000`)
}

func TestIntegrationSettingsAreSavedInPlace(t *testing.T) {
	a, db, telegram := newCardApp(t)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(1, 5, "/settings"))
	deliverAllRepliesForTest(t, a)
	calls := telegram.take()
	if len(calls) != 1 || !strings.HasPrefix(calls[0].text, "*Налаштування*") || !strings.Contains(calls[0].markup, "Зведення: вимкнено") {
		t.Fatalf("settings: %+v", calls)
	}
	step := func(id int, data, text, markup, state string) {
		t.Helper()
		update := orderedCallback(id, 5, data)
		update.CallbackQuery.Message.MessageID, update.CallbackQuery.Message.Date = 9, 1
		processOrderedUpdateForTest(t, a, update)
		deliverAllRepliesForTest(t, a)
		calls := telegram.take()
		if len(calls) != 1 || calls[0].method != "editMessageText" || !strings.HasPrefix(calls[0].text, text) || !strings.Contains(calls[0].markup, markup) {
			t.Fatalf("%s: %+v", data, calls)
		}
		assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 5 AND `+state)
	}
	step(2, "settings_quiet_on", "*Налаштування*", "Уночі: без звуку", "quiet_nights AND NOT is_subscribed AND digest_minute = 540")
	step(4, "settings_lang_en", "*Settings*", "At night: silent", "language_code = 'en' AND quiet_nights")
	step(5, "digest_on", "*Daily summary at 09:00*", "settings_menu", "is_subscribed AND quiet_nights")
	step(6, "settings_menu", "*Settings*", "Summary: daily at 09:00", "is_subscribed")
	step(7, "int_360", "Done.", "digest_menu", "interval_minutes = 360")
	step(8, "settings_menu", "*Settings*", "Summary: every 6 h", "is_subscribed")
	step(10, "settings_quiet_off", "*Settings*", "At night: with sound", "NOT quiet_nights")
	// Старіша кнопка, яка прийшла пізніше, нічого не змінює.
	processOrderedUpdateForTest(t, a, orderedCallback(9, 5, "settings_quiet_on"))
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 5 AND NOT quiet_nights`)
}

func TestIntegrationQuietNightsSilenceMessages(t *testing.T) {
	now := time.Now().UTC()
	zone := func(hour int) *time.Location {
		return time.FixedZone("test", hour*3600-(now.Hour()*3600+now.Minute()*60))
	}
	for _, tc := range []struct {
		name   string
		hour   int
		quiet  bool
		silent bool
	}{{"quiet night", 2, true, true}, {"loud night", 2, false, false}, {"day", 12, true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			a, db, telegram := newCardApp(t)
			a.kyivLoc = zone(tc.hour)
			insertSubscriber(t, db, 5, true, 60, "ua", now.Add(-2*time.Hour))
			requireSQL(t, db, `UPDATE subscribers SET quiet_nights = $1`, tc.quiet)
			processAlertCommandForTest(t, a, 1, 5, "/alerts BTC +5")
			if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 66000); n != 1 || err != nil {
				t.Fatalf("triggered %d, %v", n, err)
			}
			createdForTest(t, a) // курс за інтервалом
			telegram.take()
			deliverAllNotificationsForTest(t, a)
			calls := telegram.take()
			if len(calls) != 2 {
				t.Fatalf("delivered %+v", calls)
			}
			for _, call := range calls {
				if call.silent != tc.silent {
					t.Errorf("silent = %t, want %t: %s", call.silent, tc.silent, call.text)
				}
			}
		})
	}
}

func TestIntegrationQuietNightsMoveToUpgradedGroup(t *testing.T) {
	a, db, _ := newCardApp(t)
	insertSubscriber(t, db, oldGroupID, true, 60, "ua", time.Now())
	requireSQL(t, db, `UPDATE subscribers SET quiet_nights = TRUE`)
	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(1))
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = $1 AND quiet_nights`, newGroupID)
}
