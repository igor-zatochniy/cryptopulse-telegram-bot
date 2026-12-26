package telegram

import (
	"encoding/json"
	"strings"
	"testing"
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
			for name, keyboard := range map[string]*Keyboard{
				"start":          StartAlertKeyboard(lang, coin, levels),
				"levels":         AlertLevelsKeyboard(lang, coin, []AlertRange{levels, levels}),
				"created":        AlertCreatedKeyboard(lang, coin, ids[:1], levels.Up, levels.Down, true),
				"created both":   AlertCreatedKeyboard(lang, coin, ids, levels.Up, 0, true),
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
	button := AlertCreatedKeyboard("ua", "BTC", []int64{1}, 65388, 59160, false).InlineKeyboard[0][0]
	if button.Text != "▼ Напиши й про $59\u00a0160" || *button.CallbackData != "alerts_both_BTC_65388_59160" {
		t.Fatalf("second level button: %q, %q", button.Text, *button.CallbackData)
	}
	keyboard := StartAlertKeyboard("ua", "BTC", AlertRange{Percent: 5, Up: 65388, Down: 59160}).InlineKeyboard
	for name, got := range map[string][2]string{
		"alerts_both_BTC_65388_59160": {keyboard[0][0].Text, *keyboard[0][0].CallbackData},
		"alerts_set_BTC_65388_59160":  {keyboard[1][0].Text, *keyboard[1][0].CallbackData},
		"alerts_set_BTC_59160_65388":  {keyboard[1][1].Text, *keyboard[1][1].CallbackData},
	} {
		if got[1] != name {
			t.Errorf("%q sends %q, want %q", got[0], got[1], name)
		}
	}
	if keyboard[1][0].Text != "▲ Лише вгору" || keyboard[1][1].Text != "▼ Лише вниз" {
		t.Errorf("one-way buttons: %q, %q", keyboard[1][0].Text, keyboard[1][1].Text)
	}
}

// Синя кнопка — наступний крок, тому на екрані їх не може бути дві.
func TestScreensHaveAtMostOnePrimaryButton(t *testing.T) {
	levels := AlertRange{Percent: 5, Up: 65388, Down: 59160}
	mine := []MyAlert{{ID: 1, Name: "BTC"}}
	for _, test := range []struct {
		name, want string
		keyboard   *Keyboard
	}{
		{"start", "Так, у будь-який бік", StartAlertKeyboard("ua", "BTC", levels)},
		{"one level", "▼ Напиши й про $59\u00a0160", AlertCreatedKeyboard("ua", "BTC", []int64{1}, 65388, 59160, true)},
		{"both levels", "Так, щоранку", AlertCreatedKeyboard("ua", "BTC", []int64{1, 2}, 65388, 0, true)},
		{"nothing to offer", "", AlertCreatedKeyboard("ua", "BTC", []int64{1, 2}, 65388, 0, false)},
		{"rise", "▲ Далі $65\u00a0388", AlertTriggeredKeyboard("ua", "BTC", true, levels)},
		{"fall", "▼ Далі $59\u00a0160", AlertTriggeredKeyboard("ua", "BTC", false, levels)},
		{"mine", "Новий алерт", MyAlertsKeyboard("ua", mine, true, true)},
		{"mine, alerts are off", "", MyAlertsKeyboard("ua", mine, false, true)},
		{"canceled", "Обрати рівень", AlertCanceledKeyboard("ua", "BTC")},
		{"help", "Новий алерт", HelpKeyboard("ua")},
		{"limit", "+5 місць: поклич друга", LimitKeyboard("ua", []SwapOption{{Label: "BTC", Callback: "x"}}, 5)},
		{"invite", "Надіслати другові", InviteKeyboard("ua", "https://t.me/bot?start=x")},
		{"friend came", "Новий алерт", InviteEarnedKeyboard("ua")},
		{"summary is off", "", DigestOffKeyboard("ua", true)},
		{"settings", "", SettingsKeyboard("ua", "x", false, true, true)},
	} {
		var primary []string
		for _, row := range test.keyboard.InlineKeyboard {
			for _, button := range row {
				if button.Style != "" {
					primary = append(primary, button.Text)
				}
			}
		}
		if got := strings.Join(primary, " | "); got != test.want {
			t.Errorf("%s: primary buttons %q, want %q", test.name, got, test.want)
		}
	}
}

func TestButtonStyleIsSentToTelegram(t *testing.T) {
	encoded, err := json.Marshal(newKeyboard(buttonRow(primary(newButton("Так", "yes")), newButton("Ні", "no"))))
	want := `{"inline_keyboard":[[{"text":"Так","callback_data":"yes","style":"primary"},{"text":"Ні","callback_data":"no"}]]}`
	if err != nil || string(encoded) != want {
		t.Errorf("keyboard = %s, %v; want %s", encoded, err, want)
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
	data := func(keyboard *Keyboard) string {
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
	for rising, want := range map[bool][2]string{
		true:  {"▲ Далі $68\u00a0683", "▼ Відкат $62\u00a0141"},
		false: {"▼ Далі $62\u00a0141", "▲ Відскок $68\u00a0683"},
	} {
		rows := AlertTriggeredKeyboard("ua", "BTC", rising, levels).InlineKeyboard
		if rows[0][0].Text != want[0] || rows[1][0].Text != want[1] || rows[1][1].Text != "Мої алерти" {
			t.Errorf("rising=%v buttons: %q, %q, %q", rising, rows[0][0].Text, rows[1][0].Text, rows[1][1].Text)
		}
	}
}
