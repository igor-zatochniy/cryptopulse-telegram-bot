package telegram

import (
	"strings"
	"testing"
)

func TestSettingsTextsExistInEveryLanguage(t *testing.T) {
	for _, lang := range []string{"en", "ru"} {
		for key, ua := range settingsMessages["ua"] {
			if text := settingsMessages[lang][key]; text == "" || strings.Count(text, "%s") != strings.Count(ua, "%s") {
				t.Errorf("%s/%s = %q, ua = %q", lang, key, text, ua)
			}
		}
	}
	if SettingsText("de", "title") != settingsMessages["ua"]["title"] {
		t.Error("unknown language has no fallback")
	}
}

func TestSettingsKeyboardOffersTheNextValue(t *testing.T) {
	data := func(lang string, quiet, alerts bool) string {
		var result []string
		for _, row := range SettingsKeyboard(lang, "x", quiet, alerts, true).InlineKeyboard {
			for _, button := range row {
				result = append(result, *button.CallbackData)
			}
		}
		return strings.Join(result, " ")
	}
	for got, want := range map[string]string{
		data("ua", false, true): "digest_menu settings_quiet_on settings_lang_en alerts_list invite_menu",
		data("en", true, true):  "digest_menu settings_quiet_off settings_lang_ru alerts_list invite_menu",
		data("ru", true, false): "digest_menu settings_quiet_off settings_lang_ua",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
