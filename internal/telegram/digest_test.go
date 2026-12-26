package telegram

import (
	"strconv"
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
}

func TestHoursKeyboardOffersEveryHour(t *testing.T) {
	rows := HoursKeyboard("ua", 23*60).InlineKeyboard
	if len(rows) != 5 || *rows[4][0].CallbackData != DigestMenuCallback {
		t.Fatalf("rows: %+v", rows)
	}
	var labels []string
	for i, row := range rows[:4] {
		for j, button := range row {
			if want := DigestTimePrefix + strconv.Itoa((i*6+j)*60); *button.CallbackData != want {
				t.Errorf("%s = %s, want %s", button.Text, *button.CallbackData, want)
			}
			labels = append(labels, button.Text)
		}
	}
	if len(labels) != 24 || labels[0] != "00" || labels[9] != "09" || labels[23] != "• 23" {
		t.Errorf("hours: %q", labels)
	}
}

func TestParseDigestTime(t *testing.T) {
	for text, want := range map[string]int{
		"7": 420, "07": 420, "7:30": 450, "07.30": 450, "0": 0, "00:00": 0, "24": 0, "24:00": 0, "23:59": 1439, "03:05": 185,
	} {
		if got, ok := ParseDigestTime(text); !ok || got != want || !AllowedDigestMinute(got) {
			t.Errorf("%q = %d, %t, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "25", "24:01", "7:60", "7:5", "7:005", "-1", "+7", "7:30:00", "730", "7 30", "сім", "7:", ":30"} {
		if got, ok := ParseDigestTime(text); ok {
			t.Errorf("%q = %d, want an error", text, got)
		}
	}
	for _, minute := range []int{-1, 1440} {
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
