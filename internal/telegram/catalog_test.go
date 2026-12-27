package telegram

import (
	"errors"
	"fmt"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestDynamicsMessagesDescribeDailyChange(t *testing.T) {
	want := map[string]string{
		"ua": "Зміна за 24 години",
		"en": "Change over 24 hours",
		"ru": "Изменение за 24 часа",
	}

	for language, expected := range want {
		if got := Text(language, "dynamics"); got != expected {
			t.Errorf("dynamics message for %s = %q, want %q", language, got, expected)
		}
	}
}

func TestIntervalKeyboardOffersDailyInterval(t *testing.T) {
	for _, row := range IntervalKeyboard("ua").InlineKeyboard {
		for _, button := range row {
			if button.CallbackData != nil && *button.CallbackData == "int_1440" {
				return
			}
		}
	}
	t.Fatal("interval keyboard has no 24-hour option")
}

func TestIsRejectedRequest(t *testing.T) {
	rejected := &tgbotapi.Error{Code: 400, Message: "Bad Request: message to edit not found"}
	if !IsRejectedRequest(rejected) || !IsRejectedRequest(fmt.Errorf("send: %w", rejected)) {
		t.Fatal("a 400 response must not be retried")
	}
	for _, err := range []error{&tgbotapi.Error{Code: 429}, &tgbotapi.Error{Code: 502}, errors.New("timeout")} {
		if IsRejectedRequest(err) {
			t.Fatalf("%v must stay retryable", err)
		}
	}
}

func TestLanguageOfTelegramApp(t *testing.T) {
	for code, want := range map[string]string{
		"uk": "ua", "en": "en", "en-GB": "en", "EN": "en", "ru": "ru", "ru-RU": "ru", "de": "ua", "pt-br": "ua", "": "ua", "eng": "ua",
	} {
		if got := LanguageOf(code); got != want {
			t.Errorf("LanguageOf(%q) = %q, want %q", code, got, want)
		}
	}
}
