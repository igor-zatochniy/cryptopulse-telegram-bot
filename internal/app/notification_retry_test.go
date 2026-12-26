package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

func TestNotificationAttemptsExhausted(t *testing.T) {
	now := time.Now().UTC()
	unavailable := &tgbotapi.Error{Code: http.StatusBadGateway}
	unreadableResult := fmt.Errorf("send: %w", &json.UnmarshalTypeError{Value: "string"})
	tests := []struct {
		name     string
		kind     string
		attempts int
		age      time.Duration
		err      error
		want     bool
	}{
		{"scheduled keeps short budget", "scheduled", workers.NotificationJobMaxAttempts, 0, unavailable, true},
		{"scheduled before limit", "scheduled", workers.NotificationJobMaxAttempts - 1, 0, unavailable, false},
		{"alert survives outage", notificationPriceAlert, 50, 23 * time.Hour, unavailable, false},
		{"alert window closed", notificationPriceAlert, 50, workers.PriceAlertDeliveryWindow, unavailable, true},
		{"late alert still gets attempts", notificationPriceAlert, 1, 48 * time.Hour, unavailable, false},
		{"accepted alert is not repeated for hours", notificationPriceAlert, workers.NotificationJobMaxAttempts, 0, unreadableResult, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			job := NotificationJob{Kind: test.kind, Attempts: test.attempts, ScheduledAt: now.Add(-test.age)}
			if got := notificationAttemptsExhausted(job, now, test.err); got != test.want {
				t.Fatalf("exhausted = %v, want %v", got, test.want)
			}
		})
	}
}

func TestNotificationSendRetryDelayLimitsPossibleDuplicates(t *testing.T) {
	lostResponse := &url.Error{Op: "Post", URL: "https://api.telegram.org", Err: io.ErrUnexpectedEOF}
	noConnection := &url.Error{Op: "Post", URL: "https://api.telegram.org", Err: &net.OpError{Op: "dial", Err: errors.New("refused")}}
	brokenConnection := &url.Error{Op: "Post", URL: "https://api.telegram.org", Err: &net.OpError{Op: "read", Err: errors.New("reset")}}
	tests := []struct {
		name string
		kind string
		err  error
		want time.Duration
	}{
		{"API rejection", notificationPriceAlert, &tgbotapi.Error{Code: http.StatusBadGateway}, 6 * time.Minute},
		{"no connection", notificationPriceAlert, noConnection, 6 * time.Minute},
		{"lost response", notificationPriceAlert, lostResponse, 32 * time.Minute},
		{"broken connection", notificationPriceAlert, brokenConnection, 32 * time.Minute},
		{"scheduled is unchanged", "scheduled", lostResponse, 6 * time.Minute},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := notificationSendRetryDelay(NotificationJob{Kind: test.kind, Attempts: 6}, test.err); got != test.want {
				t.Fatalf("delay = %s, want %s", got, test.want)
			}
		})
	}
}

func TestTelegramUpdateNeedsProcessing(t *testing.T) {
	text := tgbotapi.Update{Message: &tgbotapi.Message{Text: "private text", Chat: &tgbotapi.Chat{ID: 1}}}
	private := func(message tgbotapi.Message) tgbotapi.Update {
		message.Chat = &tgbotapi.Chat{ID: 1, Type: "private"}
		return tgbotapi.Update{Message: &message}
	}
	command := textCommandUpdate("/price")
	migration := tgbotapi.Update{Message: &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: -1}, MigrateToChatID: -1001}}
	callback := tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{ID: "1", Data: "refresh_price"}}
	edited := tgbotapi.Update{EditedMessage: command.Message}
	for name, test := range map[string]struct {
		update tgbotapi.Update
		want   bool
	}{
		"plain text": {text, false}, "private text": {private(tgbotapi.Message{Text: "btc 55000"}), true}, "sticker": {private(tgbotapi.Message{}), false}, "edited message": {edited, false}, "empty": {tgbotapi.Update{}, false},
		"command": {command, true}, "callback": {callback, true}, "group upgrade": {migration, true},
	} {
		if got := telegramUpdateNeedsProcessing(test.update); got != test.want {
			t.Errorf("%s: needs processing = %v, want %v", name, got, test.want)
		}
	}
}

func textCommandUpdate(command string) tgbotapi.Update {
	return tgbotapi.Update{Message: &tgbotapi.Message{
		Text:     command,
		Chat:     &tgbotapi.Chat{ID: 1},
		Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(command)}},
	}}
}
