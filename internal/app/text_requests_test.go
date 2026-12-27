package app

import (
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func TestRequestedLevelFollowsThePrice(t *testing.T) {
	a := newScreenTestApp(time.Now().UTC()) // BTC 62274.4, ETH 1720.15, SOL 142.1, BNB 571.2
	for text, want := range map[string]struct {
		symbol string
		target float64
	}{
		"btc 70.000": {"BTCUSDT", 70000}, "sol 150.500": {"SOLUSDT", 150.5}, "eth 1577.5": {"ETHUSDT", 1578}, "btc 5": {"BTCUSDT", 5},
		"70000": {"BTCUSDT", 70000}, "2,000": {"ETHUSDT", 2000}, "120": {"SOLUSDT", 120},
		"1000": {"", 0}, // поруч і ETH, і BNB
		"9000": {"", 0},
	} {
		request, ok := apptelegram.ParseAlertRequest(text)
		if !ok {
			t.Fatalf("%q is unclear", text)
		}
		if symbol, target := a.requestedLevel(request); symbol != want.symbol || target != want.target {
			t.Errorf("%q = %s %v, want %s %v", text, symbol, target, want.symbol, want.target)
		}
	}
}

func TestOppositeLevel(t *testing.T) {
	for _, tc := range [][3]float64{{100, 105, 95}, {100, 95, 105}, {100, 150, 50}, {100, 151, 0}, {62274, 70000, 54548}} {
		if got := oppositeLevel(tc[0], tc[1]); got != tc[2] {
			t.Errorf("opposite of %v from %v = %v, want %v", tc[1], tc[0], got, tc[2])
		}
	}
}

func TestStoredMessageKeepsOnlyTheRequest(t *testing.T) {
	private := &tgbotapi.Chat{ID: 5, Type: "private", FirstName: "Ivan", UserName: "ivan"}
	sender := &tgbotapi.User{ID: 5, FirstName: "Ivan", UserName: "ivan"}
	for name, tc := range map[string]struct {
		message tgbotapi.Message
		want    string
	}{
		"request":      {tgbotapi.Message{Text: "btc 55000"}, `"text":"btc 55000"`},
		"private text": {tgbotapi.Message{Text: "мій пароль qwerty"}, `"text":"?"`},
		"forwarded":    {tgbotapi.Message{Text: "eth 9000", ForwardDate: 50}, `"text":"?"`},
		"other coin":   {tgbotapi.Message{Text: "мій doge на 100500 коштує"}, `"text":"DOGE"`},
		"voice":        {tgbotapi.Message{Voice: &tgbotapi.Voice{FileID: "secret"}}, `"voice":{"file_id":""`},
		"photo":        {tgbotapi.Message{Photo: []tgbotapi.PhotoSize{{FileID: "secret"}}, Caption: "secret"}, `"voice":{"file_id":""`},
	} {
		tc.message.MessageID, tc.message.Date, tc.message.Chat, tc.message.From = 3, 100, private, sender
		for _, edited := range []bool{false, true} {
			update := tgbotapi.Update{UpdateID: 7, Message: &tc.message}
			if edited {
				if tc.message.Text == "" {
					continue // Зміна файлу або підпису нічого не просить.
				}
				update = tgbotapi.Update{UpdateID: 7, EditedMessage: &tc.message}
			}
			if !telegramUpdateNeedsProcessing(update) {
				t.Errorf("%s is ignored, edited = %t", name, edited)
			}
			payload, err := storedMessageUpdate(update)
			if err != nil {
				t.Fatal(err)
			}
			stored := string(payload)
			if !strings.Contains(stored, tc.want) || !strings.Contains(stored, `"message_id":3`) || !strings.Contains(stored, `"private"`) ||
				strings.Contains(stored, `"edited_message"`) != edited {
				t.Errorf("%s is stored as %s", name, stored)
			}
			for _, leaked := range []string{"ivan", "Ivan", "secret", "qwerty", "9000", "100500"} {
				if strings.Contains(stored, leaked) {
					t.Errorf("%s leaks %q: %s", name, leaked, stored)
				}
			}
		}
	}
}

func TestServiceMessagesAreIgnored(t *testing.T) {
	private, group := &tgbotapi.Chat{ID: 5, Type: "private"}, &tgbotapi.Chat{ID: -5, Type: "group"}
	for name, update := range map[string]tgbotapi.Update{
		"pinned":        {Message: &tgbotapi.Message{Chat: private, PinnedMessage: &tgbotapi.Message{}}},
		"group sticker": {Message: &tgbotapi.Message{Chat: group, Sticker: &tgbotapi.Sticker{}}},
		"group edit":    {EditedMessage: &tgbotapi.Message{Chat: group, Text: "btc 70000"}},
		"live location": {EditedMessage: &tgbotapi.Message{Chat: private, Location: &tgbotapi.Location{}}},
	} {
		if telegramUpdateNeedsProcessing(update) {
			t.Errorf("%s asks nothing of the bot", name)
		}
	}
}

func TestHelpScreenSuitsTheChat(t *testing.T) {
	a := newScreenTestApp(time.Now().UTC())
	for _, lang := range []string{"ua", "en", "ru"} {
		if got := a.helpScreen(1, lang, "help"); !strings.Contains(got.text, "`btc 69000`") || strings.Contains(got.text, "/alerts") ||
			keyboardData(got.keyboard) != "alerts_coin_BTC alerts_home settings_menu" {
			t.Errorf("%s private help: %+v", lang, got)
		}
		if got := a.helpScreen(-1, lang, "help").text; !strings.Contains(got, "`/alerts btc 69000`") {
			t.Errorf("%s group help: %s", lang, got)
		}
	}
}

func TestIsNight(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{kyivLoc: kyiv}
	for hour, want := range map[int]bool{22: false, 23: true, 0: true, 6: true, 7: false, 12: false} {
		if got := a.isNight(time.Date(2026, time.December, 26, hour, 0, 0, 0, kyiv)); got != want {
			t.Errorf("%d:00 night = %t", hour, got)
		}
	}
}
