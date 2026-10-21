package app

import (
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestAcceptsTelegramCommand(t *testing.T) {
	a := &App{bot: &tgbotapi.BotAPI{Self: tgbotapi.User{UserName: "cryptopulse_bot"}}}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"/subscribe", true},
		{"/subscribe@cryptopulse_bot", true},
		{"/subscribe@CryptoPulse_Bot", true},
		{"/unsubscribe@other_service_bot", false},
		{"/subscribe@cryptopulse_bot_extra", false},
		{"/subscribe@", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			message := &tgbotapi.Message{
				Text:     tc.text,
				Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(tc.text)}},
			}
			if got := a.acceptsTelegramCommand(message); got != tc.want {
				t.Fatalf("acceptsTelegramCommand(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
	if !a.acceptsTelegramCommand(nil) || !a.acceptsTelegramCommand(&tgbotapi.Message{Text: "hello"}) {
		t.Fatal("updates without commands must not be filtered")
	}
}
