package telegram

import (
	"errors"
	"fmt"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestSubscriptionMessagesDoNotPromiseFixedInterval(t *testing.T) {
	want := map[string]string{
		"ua": "✅ Підписка активована! Змінити частоту: /interval",
		"en": "✅ Subscription activated! Change frequency: /interval",
		"ru": "✅ Подписка активирована! Изменить частоту: /interval",
	}

	for language, expected := range want {
		if got := Text(language, "subscribe"); got != expected {
			t.Errorf("subscription message for %s = %q, want %q", language, got, expected)
		}
	}
}

func TestDynamicsMessagesDescribePreviousSuccessfulUpdate(t *testing.T) {
	want := map[string]string{
		"ua": "Зміна від попереднього успішного оновлення",
		"en": "Change since the previous successful update",
		"ru": "Изменение с предыдущего успешного обновления",
	}

	for language, expected := range want {
		if got := Text(language, "dynamics"); got != expected {
			t.Errorf("dynamics message for %s = %q, want %q", language, got, expected)
		}
	}
}

func TestIntervalKeyboardOffersPromisedDailyInterval(t *testing.T) {
	for _, row := range IntervalKeyboard("ua").InlineKeyboard {
		for _, button := range row {
			if button.CallbackData != nil && *button.CallbackData == "int_1440" {
				return
			}
		}
	}
	t.Fatal("interval keyboard has no 24-hour option promised by the welcome message")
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
