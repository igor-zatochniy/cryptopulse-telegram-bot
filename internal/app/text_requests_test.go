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

func TestStoredTextUpdateKeepsOnlyTheRequest(t *testing.T) {
	message := func(text string, forwarded int) tgbotapi.Update {
		return tgbotapi.Update{UpdateID: 7, Message: &tgbotapi.Message{
			MessageID: 3, Date: 100, Text: text, ForwardDate: forwarded, From: &tgbotapi.User{ID: 5, FirstName: "Ivan", UserName: "ivan"},
			Chat: &tgbotapi.Chat{ID: 5, Type: "private", FirstName: "Ivan", UserName: "ivan"},
		}}
	}
	for text, tc := range map[string]struct {
		update tgbotapi.Update
		kept   bool
	}{
		"btc 55000": {message("btc 55000", 0), true}, "мій пароль qwerty": {message("мій пароль qwerty", 0), false}, "eth 9000": {message("eth 9000", 50), false},
	} {
		payload, err := storedTextUpdate(tc.update)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(payload), text) != tc.kept || strings.Contains(strings.ToLower(string(payload)), "ivan") || !strings.Contains(string(payload), `"private"`) {
			t.Errorf("%q is stored as %s", text, payload)
		}
	}
}

func TestHelpScreenSuitsTheChat(t *testing.T) {
	a := newScreenTestApp(time.Now().UTC())
	for _, lang := range []string{"ua", "en", "ru"} {
		if got := a.helpScreen(1, lang); !strings.Contains(got.text, "`btc 69000`") || strings.Contains(got.text, "/alerts") ||
			keyboardData(got.keyboard) != "alerts_coin_BTC alerts_home settings_menu" {
			t.Errorf("%s private help: %+v", lang, got)
		}
		if got := a.helpScreen(-1, lang).text; !strings.Contains(got, "`/alerts btc 69000`") {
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
