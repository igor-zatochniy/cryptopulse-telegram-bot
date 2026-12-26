package telegram

import (
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestDigestTextsExistInEveryLanguage(t *testing.T) {
	for _, lang := range []string{"en", "ru"} {
		for key, ua := range digestMessages["ua"] {
			text := digestMessages[lang][key]
			if text == "" || strings.Count(text, "%s") != strings.Count(ua, "%s") {
				t.Errorf("%s/%s = %q, ua = %q", lang, key, text, ua)
			}
		}
		if len(digestMessages[lang]) != len(digestMessages["ua"]) {
			t.Errorf("%s has %d texts, ua has %d", lang, len(digestMessages[lang]), len(digestMessages["ua"]))
		}
	}
	if DigestText("de", "off") != digestMessages["ua"]["off"] {
		t.Error("unknown language has no fallback")
	}
}

func TestScheduleKeyboardMarksTheChosenTime(t *testing.T) {
	var marked []string
	times := 0
	for _, row := range ScheduleKeyboard("ua", DefaultDigestMinute).InlineKeyboard {
		for _, button := range row {
			if strings.HasPrefix(*button.CallbackData, DigestTimePrefix) {
				times++
			}
			if strings.HasPrefix(button.Text, "•") {
				marked = append(marked, button.Text+" "+*button.CallbackData)
			}
		}
	}
	if times != len(digestMinutes) || len(marked) != 1 || marked[0] != "• 09:00 digest_at_540" {
		t.Errorf("%d times, marked %q", times, marked)
	}
	for _, minute := range []int{-1, 0, 541, 1440} {
		if AllowedDigestMinute(minute) {
			t.Errorf("minute %d is allowed", minute)
		}
	}
}

func TestDigestKeyboardsWithoutAlertsHaveNoAlertButtons(t *testing.T) {
	for name, keyboard := range map[string]*tgbotapi.InlineKeyboardMarkup{
		"digest": DigestKeyboard("ua", false), "off": DigestOffKeyboard("ua", false),
	} {
		for _, row := range keyboard.InlineKeyboard {
			for _, button := range row {
				if strings.HasPrefix(*button.CallbackData, "alerts_") {
					t.Errorf("%s: %+v", name, button)
				}
			}
		}
	}
}

func TestDaysAndIntervalsAreReadable(t *testing.T) {
	for want, got := range map[string]string{
		"26 грудня": FormatDay("ua", 26, 12), "January 1": FormatDay("en", 1, 1), "9 мая": FormatDay("ru", 9, 5),
		"15 хв": FormatInterval("ua", 15), "6 год": FormatInterval("ua", 360), "24 h": FormatInterval("en", 1440), "07:00": FormatDigestMinute(420),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
