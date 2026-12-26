package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func historyForTest(price float64, now time.Time) PriceHistory {
	day, month := make([]float64, 96), make([]float64, 90)
	for i := range day {
		day[i] = price * (1 - 0.0001*float64(len(day)-i))
	}
	for i := range month {
		month[i] = price * (1 - 0.001*float64(len(month)-i))
	}
	return PriceHistory{Day: day, Month: month, UpdatedAt: now}
}

func newCardTestApp(now time.Time) *App {
	a := newScreenTestApp(now)
	a.priceCardsEnabled = true
	for _, coin := range apptelegram.AlertCoins {
		entry, _ := a.priceCache.Load(coin + "USDT")
		a.priceCache.StoreHistory(coin+"USDT", historyForTest(entry.Current, now))
	}
	return a
}

func TestScreensCarryCardsAndKeepFullText(t *testing.T) {
	now := time.Now().UTC()
	a := newCardTestApp(now)
	up := priceAlert{ID: 1, Symbol: "BTCUSDT", Percent: 5, Base: 62274.4, Target: 65388}
	down := priceAlert{ID: 2, Symbol: "BTCUSDT", Percent: -5, Base: 62274.4, Target: 59161}
	for _, lang := range []string{"ua", "en", "ru"} {
		up.Lang, down.Lang = lang, lang
		one := a.alertCreatedScreen(lang, "BTCUSDT", []priceAlert{up}, 59161, true)
		both := a.alertCreatedScreen(lang, "BTCUSDT", []priceAlert{up, down}, 0, true)
		for name, tc := range map[string]struct {
			card *messageCard
			kind cards.Kind
			text string
		}{
			"start":     {a.startScreen(1, lang, now).card, cards.Start, a.startScreen(1, lang, now).text},
			"levels":    {a.alertLevelsScreen(1, lang, "SOLUSDT", "", now).card, cards.Levels, a.alertLevelsScreen(1, lang, "SOLUSDT", "", now).text},
			"one":       {one.card, cards.Watching, one.text},
			"both":      {both.card, cards.Watching, both.text},
			"triggered": {a.triggeredCard(down, 59100, now), cards.Triggered, a.priceAlertTriggeredText(down, 59100, now)},
		} {
			if tc.card == nil || tc.card.Card.Kind != tc.kind {
				t.Errorf("%s/%s card: %+v", lang, name, tc.card)
				continue
			}
			caption := tc.card.Caption
			if caption == "" {
				caption = tc.text
			}
			if !fitsCaption(caption) || strings.Contains(caption, "%!") {
				t.Errorf("%s/%s caption is not usable: %q", lang, name, caption)
			}
			if _, err := a.cardImages.render(tc.card.Card); err != nil {
				t.Errorf("%s/%s: %v", lang, name, err)
			}
			restored := decodeMessageCard(tc.card.encode())
			if restored == nil || restored.Caption != tc.card.Caption || restored.Card.Price != tc.card.Card.Price {
				t.Errorf("%s/%s changed in the queue: %+v", lang, name, restored)
			}
		}
	}

	start := a.startScreen(1, "ua", now)
	if want := "*Написати, коли BTC зрушить на 5%?*\nАбо напиши свою ціну: `btc 69000`"; start.card.Caption != want {
		t.Errorf("start caption:\n%s\nwant:\n%s", start.card.Caption, want)
	}
	if stale := a.startScreen(1, "ua", now.Add(2*time.Minute)); !strings.Contains(stale.card.Caption, "застаріла") {
		t.Errorf("stale prices are not marked under the card:\n%s", stale.card.Caption)
	}
	if card := start.card.Card; card.Up != 65388 || card.Down != 59161 || len(card.Quotes) != 4 || card.Change == nil {
		t.Errorf("start card: %+v", card)
	}
}

func TestCardsAreSkippedWithoutHistoryOrWhenDisabled(t *testing.T) {
	now := time.Now().UTC()
	disabled := newCardTestApp(now)
	disabled.priceCardsEnabled = false
	for name, a := range map[string]*App{"no history": newScreenTestApp(now), "disabled": disabled} {
		if a.startScreen(1, "ua", now).card != nil || a.alertLevelsScreen(1, "ua", "BTCUSDT", "", now).card != nil {
			t.Errorf("%s: card is still attached", name)
		}
	}
	outdated := newCardTestApp(now)
	if card := outdated.startScreen(1, "ua", now.Add(historyFreshnessLimit+time.Minute)).card; card != nil {
		t.Errorf("outdated history still draws a card: %+v", card)
	}
}

func TestHistoryRequiresValidCandles(t *testing.T) {
	candle := `[1,"1","2","0.5","62274.0123","9",2,"3",4,"5","6","0"]`
	var body string
	a := &App{priceCache: &PriceCache{store: make(map[string]PriceEntry)}}
	a.httpClient = &http.Client{Transport: quoteTransport(func(request *http.Request) string {
		if request.URL.Path != "/api/v3/klines" {
			t.Errorf("unexpected request %s", request.URL)
		}
		return body
	})}
	ctx := context.Background()

	body = "[" + strings.TrimSuffix(strings.Repeat(candle+",", 90), ",") + "]"
	a.fetchAndCacheHistory(ctx)
	history := a.priceCache.History("BTCUSDT", time.Now())
	if len(history.Day) != 90 || len(history.Month) != 90 || history.Day[0] != 62274 {
		t.Fatalf("history: %d day, %d month, first=%v", len(history.Day), len(history.Month), history.Day)
	}
	for name, invalid := range map[string]string{
		"too short": "[" + candle + "]",
		"not json":  "oops",
		"no close":  "[" + strings.TrimSuffix(strings.Repeat(`[1,"1"],`, 90), ",") + "]",
		"bad price": "[" + strings.TrimSuffix(strings.Repeat(strings.Replace(candle, "62274.0123", "0", 1)+",", 90), ",") + "]",
	} {
		body = invalid
		if closes, err := a.fetchCloses(ctx, "BTCUSDT", "15m", 90); err == nil {
			t.Errorf("%s accepted: %v", name, closes)
		}
	}
}

func TestCardImagesAreReused(t *testing.T) {
	now := time.Now().UTC()
	a := newCardTestApp(now)
	first := a.startScreen(1, "ua", now).card.Card
	original, err := a.cardImages.render(first)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := a.cardImages.render(first); err != nil || &again[0] != &original[0] {
		t.Errorf("same card was drawn twice: %v", err)
	}
	for i := range rememberedCards + 3 {
		card := first
		card.Price += float64(i + 1)
		if _, err := a.cardImages.render(card); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.cardImages.recent) != rememberedCards {
		t.Errorf("remembered %d cards, want %d", len(a.cardImages.recent), rememberedCards)
	}
}

// Бібліотека губить error_code у відповіді на завантаження файлу; без нього блокування бота здавалося б тимчасовою помилкою.
func TestPhotoErrorsKeepTheirMeaning(t *testing.T) {
	var status int
	var description, extra string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":%d,"description":%q%s}`, status, description, extra)
	}))
	defer server.Close()
	bot, err := tgbotapi.NewBotAPIWithClient("1:test", server.URL+"/bot%s/%s", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	a := newCardTestApp(now)
	a.bot = bot
	start := a.startScreen(1, "ua", now)

	for _, tc := range []struct {
		status      int
		description string
		extra       string
		handled     bool
	}{
		{403, "Forbidden: bot was blocked by the user", "", true},
		{429, "Too Many Requests: retry after 7", `,"parameters":{"retry_after":7}`, true},
		{400, "Bad Request: chat not found", "", true},
		{400, "Bad Request: group chat was upgraded", `,"parameters":{"migrate_to_chat_id":-100500}`, true},
		{500, "Internal Server Error", "", true},
		{400, "Bad Request: not enough rights to send photos to the chat", "", false},
	} {
		status, description, extra = tc.status, tc.description, tc.extra
		for _, messageID := range []int{0, 55} {
			_, handled, err := a.sendCard(42, messageID, start.card, start.text, start.keyboard)
			if handled != tc.handled {
				t.Errorf("%s: handled=%v, want %v", tc.description, handled, tc.handled)
			}
			if !tc.handled {
				continue
			}
			var telegramErr *tgbotapi.Error
			if !errors.As(err, &telegramErr) || telegramErr.Code != tc.status {
				t.Errorf("%s: error %v lost code %d", tc.description, err, tc.status)
			}
		}
	}

	broken := *start.card
	broken.Card.Price = math.NaN()
	if _, handled, err := a.sendCard(42, 0, &broken, start.text, nil); handled || err != nil {
		t.Errorf("broken card: handled=%v, err=%v; want a text message", handled, err)
	}
}
