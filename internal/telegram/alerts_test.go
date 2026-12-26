package telegram

import (
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestAlertTranslationsAreComplete(t *testing.T) {
	for lang, messages := range alertMessages {
		if len(messages) != len(alertMessages["ua"]) {
			t.Errorf("%s has %d alert texts, want %d", lang, len(messages), len(alertMessages["ua"]))
		}
		for key, ukrainian := range alertMessages["ua"] {
			if messages[key] == "" {
				t.Errorf("missing %s/%s", lang, key)
			}
			if got, want := strings.Count(messages[key], "%s"), strings.Count(ukrainian, "%s"); got != want {
				t.Errorf("%s/%s has %d placeholders, want %d", lang, key, got, want)
			}
		}
	}
	for lang, texts := range messages {
		for key, ukrainian := range messages["ua"] {
			if texts[key] == "" {
				t.Errorf("missing %s/%s", lang, key)
			}
			if got, want := strings.Count(texts[key], "%s"), strings.Count(ukrainian, "%s"); got != want {
				t.Errorf("%s/%s has %d placeholders, want %d", lang, key, got, want)
			}
		}
	}
}

func TestAlertKeyboardsFitTelegramLimits(t *testing.T) {
	levels := AlertRange{Percent: 5, Up: 999999999.9999, Down: 999999998.9999}
	ids := []int64{9223372036854775806, 9223372036854775807}
	for lang := range alertMessages {
		for _, coin := range AlertCoins {
			for name, keyboard := range map[string]*tgbotapi.InlineKeyboardMarkup{
				"start":          StartAlertKeyboard(lang, coin, levels),
				"levels":         AlertLevelsKeyboard(lang, coin, []AlertRange{levels, levels}),
				"created":        AlertCreatedKeyboard(lang, coin, ids[:1], levels.Up, levels.Down),
				"created both":   AlertCreatedKeyboard(lang, coin, ids, levels.Up, 0),
				"triggered rise": AlertTriggeredKeyboard(lang, coin, true, levels),
				"triggered fall": AlertTriggeredKeyboard(lang, coin, false, levels),
				"canceled":       AlertCanceledKeyboard(lang, coin),
				"retry":          AlertRetryKeyboard(lang, coin),
				"home":           AlertHomeKeyboard(lang),
				"list":           AlertListKeyboard(lang),
				"mine":           MyAlertsKeyboard(lang, []MyAlert{{ID: ids[0], Name: coin + " $999 999 999"}, {ID: ids[1], Name: coin, Removed: true}}, true, false),
			} {
				for _, row := range keyboard.InlineKeyboard {
					for _, button := range row {
						if button.CallbackData == nil || len(*button.CallbackData) == 0 || len(*button.CallbackData) > 64 ||
							button.Text == "" || strings.Contains(button.Text, "%!") {
							t.Errorf("invalid %s/%s button: %+v", lang, name, button)
						}
					}
				}
			}
		}
	}
}

// Число на кнопці, число в callback і поріг алерта мають збігатися.
func TestAlertButtonShowsExactlyTheCallbackPrice(t *testing.T) {
	keyboard := StartAlertKeyboard("ua", "BTC", AlertRange{Percent: 5, Up: 65388, Down: 59160})
	button := keyboard.InlineKeyboard[0][0]
	if button.Text != "▲ Коли виросте до $65\u00a0388" || *button.CallbackData != "alerts_set_BTC_65388_59160" {
		t.Fatalf("rise button: %q, %q", button.Text, *button.CallbackData)
	}
	button = keyboard.InlineKeyboard[1][0]
	if button.Text != "▼ Коли впаде до $59\u00a0160" || *button.CallbackData != "alerts_set_BTC_59160_65388" {
		t.Fatalf("fall button: %q, %q", button.Text, *button.CallbackData)
	}
	if data := *keyboard.InlineKeyboard[2][0].CallbackData; data != "alerts_both_BTC_65388_59160" {
		t.Fatalf("both button: %q", data)
	}
}

func TestAlertCallbacksRoundTrip(t *testing.T) {
	for _, pair := range [][2]float64{{65388, 59160}, {59160, 65388}, {149.21, 134.99}, {0.0123, 0.0119}} {
		coin, first, second, ok := ParseAlertTargets(AlertSetCallback("SOL", pair[0], pair[1]), AlertSetPrefix)
		if !ok || coin != "SOL" || first != pair[0] || second != pair[1] {
			t.Errorf("%v parsed as %q %v %v %v", pair, coin, first, second, ok)
		}
	}
	coin, ids, ok := ParseAlertUndo(AlertUndoCallback("BTC", []int64{12, 13}))
	if !ok || coin != "BTC" || len(ids) != 2 || ids[0] != 12 || ids[1] != 13 {
		t.Errorf("undo parsed as %q %v %v", coin, ids, ok)
	}
	for _, data := range []string{
		"alerts_set_BTC", "alerts_set_BTC_1", "alerts_set_BTC_1_1", "alerts_set_BTC_0_1", "alerts_set_BTC_-1_2",
		"alerts_set_BTC_NaN_1", "alerts_set_BTC_1e9_1", "alerts_set_BTC_1_2_3", "alerts_both_BTC_2_1", "alerts_set_BTC_1.00001_1",
	} {
		if _, _, _, ok := ParseAlertTargets(data, AlertSetPrefix); ok {
			t.Errorf("accepted %q", data)
		}
	}
	for _, data := range []string{"alerts_undo_BTC", "alerts_undo_BTC_0", "alerts_undo_BTC_-1", "alerts_undo_BTC_x", "alerts_undo_BTC_1_2_3"} {
		if _, _, ok := ParseAlertUndo(data); ok {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestMyAlertsKeyboardRemovesAndRestoresInPlace(t *testing.T) {
	data := func(keyboard *tgbotapi.InlineKeyboardMarkup) string {
		var rows []string
		for _, row := range keyboard.InlineKeyboard {
			var buttons []string
			for _, button := range row {
				buttons = append(buttons, button.Text+"="+*button.CallbackData)
			}
			rows = append(rows, strings.Join(buttons, ", "))
		}
		return strings.Join(rows, "\n")
	}
	short := []MyAlert{{ID: 1, Name: "BTC"}, {ID: 2, Name: "SOL", Removed: true}, {ID: 3, Name: "ETH"}, {ID: 4, Name: "BNB"}}
	if got, want := data(MyAlertsKeyboard("ua", short, true, false)), "Новий алерт=alerts_coin_BTC\n"+
		"✕ BTC=alerts_del_1, Повернути=alerts_back_2, ✕ ETH=alerts_del_3\n✕ BNB=alerts_del_4\n"+
		"Курс зараз=alerts_home, 🔄 Оновити=alerts_list"; got != want {
		t.Errorf("keyboard:\n%s\nwant:\n%s", got, want)
	}
	priced := []MyAlert{{ID: 1, Name: "BTC $51 926"}, {ID: 2, Name: "BTC $46 981"}, {ID: 3, Name: "ETH"}}
	if got := MyAlertsKeyboard("ua", priced, true, false).InlineKeyboard; len(got) != 4 || len(got[1]) != 2 || len(got[2]) != 1 {
		t.Errorf("priced buttons: %+v", got)
	}
	// Коли алерти вимкнено, поставити чи повернути їх не можна, а прибрати можна.
	if got := data(MyAlertsKeyboard("ua", short[:2], false, false)); strings.Contains(got, "alerts_coin") || strings.Contains(got, "alerts_back") ||
		!strings.Contains(got, "alerts_del_1") {
		t.Errorf("disabled keyboard:\n%s", got)
	}
}

func TestTriggeredKeyboardContinuesTheMove(t *testing.T) {
	levels := AlertRange{Percent: 5, Up: 68683, Down: 62141}
	rise := AlertTriggeredKeyboard("ua", "BTC", true, levels).InlineKeyboard[0]
	if rise[0].Text != "▲ Далі $68\u00a0683" || rise[1].Text != "▼ Відкат $62\u00a0141" {
		t.Errorf("rise buttons: %q, %q", rise[0].Text, rise[1].Text)
	}
	fall := AlertTriggeredKeyboard("ua", "BTC", false, levels).InlineKeyboard[0]
	if fall[0].Text != "▼ Далі $62\u00a0141" || fall[1].Text != "▲ Відскок $68\u00a0683" {
		t.Errorf("fall buttons: %q, %q", fall[0].Text, fall[1].Text)
	}
}
