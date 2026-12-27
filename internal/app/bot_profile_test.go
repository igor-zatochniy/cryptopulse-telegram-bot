package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf16"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func TestProfileIsWrittenOnceInEveryLanguage(t *testing.T) {
	stored := map[string]string{"description:en": "Old text", "description:ru": "Старый текст"}
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		name := map[bool]string{true: "short_description", false: "description"}[strings.HasSuffix(method, "ShortDescription")]
		key := name + ":" + r.FormValue("language_code")
		result := any(true)
		switch {
		case method == "getMe":
			result = map[string]any{"id": 1, "is_bot": true, "first_name": "x", "username": "x_bot"}
		case strings.HasPrefix(method, "get"):
			result = map[string]string{name: stored[key]}
		default:
			writes++
			stored[key] = r.FormValue(name)
		}
		body, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		_, _ = w.Write(body)
	}))
	defer server.Close()
	bot, err := tgbotapi.NewBotAPIWithClient("1:x", server.URL+"/bot%s/%s", server.Client())
	if err != nil {
		t.Fatal(err)
	}

	a := &App{bot: bot}
	a.syncProfile(t.Context())
	if writes != 0 {
		t.Fatalf("profile promises alerts while they are off: %d writes", writes)
	}
	a.priceAlertsEnabled = true
	a.syncProfile(t.Context())
	a.syncProfile(t.Context())
	if writes != 8 {
		t.Errorf("%d writes, want 8: two texts in four locales, once", writes)
	}
	for code, lang := range map[string]string{"": "ua", "uk": "ua", "en": "en", "ru": "ua"} {
		want := apptelegram.BotProfile(lang)
		if stored["short_description:"+code] != want.About || stored["description:"+code] != want.Description {
			t.Errorf("profile for %q: %q, %q", code, stored["short_description:"+code], stored["description:"+code])
		}
	}
}

func TestProfileFitsTelegramAndMatchesTheBot(t *testing.T) {
	for _, lang := range []string{"ua", "en"} {
		profile := apptelegram.BotProfile(lang)
		about, description := len(utf16.Encode([]rune(profile.About))), len(utf16.Encode([]rune(profile.Description)))
		if about == 0 || about > 120 || description == 0 || description > 512 {
			t.Errorf("%s lengths: about %d of 120, description %d of 512", lang, about, description)
		}
		if !strings.Contains(profile.Description, fmt.Sprintf(" %d ", basePlaces)) {
			t.Errorf("%s profile does not name the limit of %d alerts", lang, basePlaces)
		}
		for _, coin := range apptelegram.AlertCoins {
			if !strings.Contains(profile.About, coin) || !strings.Contains(profile.Description, coin) {
				t.Errorf("%s profile does not name %s", lang, coin)
			}
		}
	}
}
