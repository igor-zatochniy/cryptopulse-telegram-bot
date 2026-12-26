package app

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

type quoteTransport func(request *http.Request) string

func (f quoteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK, Header: make(http.Header), Request: request,
		Body: io.NopCloser(strings.NewReader(f(request))),
	}, nil
}

func newScreenTestApp(now time.Time) *App {
	a := &App{priceCache: &PriceCache{store: make(map[string]PriceEntry)}, kyivLoc: time.UTC, priceAlertsEnabled: true}
	for symbol, quote := range map[string][2]float64{
		"BTCUSDT": {62274.4, 61149.2}, "ETHUSDT": {1720.15, 1730.88}, "SOLUSDT": {142.1, 142.1}, "BNBUSDT": {571.2, 0}, uahRateSymbol: {45.74, 0},
	} {
		a.priceCache.StoreAt(symbol, quote[0], now)
		if quote[1] > 0 {
			a.priceCache.StoreDayOpen(symbol, quote[1], now)
		}
	}
	return a
}

func keyboardData(keyboard *apptelegram.Keyboard) string {
	var data []string
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			data = append(data, *button.CallbackData)
		}
	}
	return strings.Join(data, " ")
}

func plainSpaces(text string) string { return strings.ReplaceAll(text, "\u00a0", " ") }

func TestStartScreenOffersOneTapAlertAtShownPrice(t *testing.T) {
	now := time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)
	got := newScreenTestApp(now).startScreen(1, "ua", now.Add(5*time.Second))
	want := "*BTC зараз $62 274*\n2 848 431 ₴ · ▲ 1.84% за добу\n\n" +
		"ETH $1 720 · ▼ 0.62%\nSOL $142.10 · 0.00%\nBNB $571.20\n🕒 _Дані станом на 12:00:00 (Київ)_\n\n" +
		"*Написати, коли BTC зрушить на 5%?*\n▲ $65 388 · ▼ $59 161\nАбо напиши свою ціну: `btc 69000`"
	if plainSpaces(got.text) != want {
		t.Errorf("start text:\n%s\nwant:\n%s", plainSpaces(got.text), want)
	}
	if data := keyboardData(got.keyboard); data != "alerts_both_BTC_65388_59161 alerts_set_BTC_65388_59161 alerts_set_BTC_59161_65388 alerts_coin_BTC" {
		t.Errorf("start buttons: %s", data)
	}
}

func TestConfirmationAsksOneQuestion(t *testing.T) {
	a := newScreenTestApp(time.Now().UTC())
	up := priceAlert{ID: 1, Symbol: "BTCUSDT", Percent: 5, Target: 65388}
	down := priceAlert{ID: 2, Symbol: "BTCUSDT", Percent: -5, Target: 59161}
	far := priceAlert{ID: 3, Symbol: "BTCUSDT", Percent: 20, Target: 74729}
	const done = "*Готово. Графіки можна закрити*\n\n"
	for name, tc := range map[string]struct {
		alerts      []priceAlert
		pair        float64
		offerDigest bool
		text, data  string
	}{
		"both levels": {
			[]priceAlert{up, down}, 0, true,
			"Напишу, коли BTC дійде до *$65 388* або впаде до *$59 161*. Зазвичай на це йде кілька днів.\n\nНадсилати ціни щоранку о 9:00, без звуку?",
			"digest_accept alerts_undo_BTC_1_2 alerts_list",
		},
		"both levels, summary is on": {
			[]priceAlert{up, down}, 0, false,
			"Напишу, коли BTC дійде до *$65 388* або впаде до *$59 161*. Зазвичай на це йде кілька днів.",
			"alerts_undo_BTC_1_2 alerts_list",
		},
		"a far level has no promised time": {
			[]priceAlert{far, down}, 0, false,
			"Напишу, коли BTC дійде до *$74 729* або впаде до *$59 161*.",
			"alerts_undo_BTC_3_2 alerts_list",
		},
		"one level": {
			[]priceAlert{up}, 59161, true,
			"Напишу, коли BTC дійде до *$65 388*.\n\nА якщо ціна піде вниз?",
			"alerts_both_BTC_65388_59161 digest_accept alerts_undo_BTC_1 alerts_list",
		},
		"the other level is already behind": {
			[]priceAlert{down}, 62000, true,
			"Напишу, коли BTC впаде до *$59 161*.\n\nНадсилати ціни щоранку о 9:00, без звуку?",
			"digest_accept alerts_undo_BTC_2 alerts_list",
		},
	} {
		got := a.alertCreatedScreen("ua", "BTCUSDT", tc.alerts, tc.pair, tc.offerDigest)
		if text := plainSpaces(got.text); text != done+tc.text {
			t.Errorf("%s:\n%s\nwant:\n%s", name, text, done+tc.text)
		}
		if data := keyboardData(got.keyboard); data != tc.data {
			t.Errorf("%s buttons: %s, want %s", name, data, tc.data)
		}
	}
}

func TestStartScreenWithoutAlertsOrPrices(t *testing.T) {
	now := time.Now().UTC()
	a := newScreenTestApp(now)
	a.priceAlertsEnabled = false
	for _, lang := range []string{"ua", "en", "ru"} {
		if got := a.startScreen(1, lang, now); strings.Contains(keyboardData(got.keyboard), "alerts_") || strings.Contains(got.text, "%!") {
			t.Errorf("%s start with disabled alerts: %+v", lang, got)
		}
	}
	empty := &App{priceCache: &PriceCache{store: make(map[string]PriceEntry)}, kyivLoc: time.UTC, priceAlertsEnabled: true}
	if got := empty.startScreen(1, "ua", now); keyboardData(got.keyboard) != "alerts_home" || !strings.Contains(got.text, "Збираю свіжі ціни") {
		t.Errorf("start without prices: %+v", got)
	}
}

func TestStalePricesAreMarkedAndLoseDailyChange(t *testing.T) {
	now := time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)
	a := newScreenTestApp(now)
	fresh := plainSpaces(a.getFormattedPricesFromCacheAt("ua", now))
	for _, want := range []string{
		"🟢 BTC *$62 274* · 2 848 431 ₴ · ▲ 1.84%", "🔴 ETH *$1 720* · 78 680 ₴ · ▼ 0.62%",
		"⚪️ SOL *$142.10* · 6 500 ₴ · 0.00%", "⚪️ BNB *$571.20* · 26 127 ₴", "💵 USD *45.74 ₴* · курс НБУ", "_Зміна за 24 години_",
	} {
		if !strings.Contains(fresh, want) {
			t.Errorf("fresh prices have no %q:\n%s", want, fresh)
		}
	}
	stale := plainSpaces(a.getFormattedPricesFromCacheAt("ua", now.Add(uahRateFreshnessLimit+time.Second)))
	if !strings.Contains(stale, "⚠️ BTC *$62 274*\n") || strings.Contains(stale, "▲") || strings.Contains(stale, "₴") || strings.Contains(stale, "Зміна за 24 години") {
		t.Errorf("stale prices:\n%s", stale)
	}
	if got := a.startScreen(1, "ua", now.Add(2*time.Minute)); !strings.Contains(got.text, "застаріла") {
		t.Errorf("stale start is not marked:\n%s", got.text)
	}
}

func TestDayOpenRequiresMatchingValidQuote(t *testing.T) {
	a := &App{priceCache: &PriceCache{store: make(map[string]PriceEntry)}}
	a.httpClient = &http.Client{Transport: quoteTransport(func(request *http.Request) string {
		symbol := request.URL.Query().Get("symbol")
		if request.URL.Path != "/api/v3/ticker/24hr" || request.URL.Query().Get("type") != "MINI" {
			t.Errorf("unexpected request %s", request.URL)
		}
		switch symbol {
		case "ETHUSDT":
			return `{"symbol":"BTCUSDT","openPrice":"1"}`
		case "SOLUSDT":
			return `{"symbol":"SOLUSDT","openPrice":"0.00000000"}`
		case "BNBUSDT":
			return `not json`
		}
		return fmt.Sprintf(`{"symbol":%q,"openPrice":"100.00","lastPrice":"999"}`, symbol)
	})}
	now := time.Now().UTC()
	for _, coin := range trackedCoins {
		a.priceCache.StoreAt(coin.Symbol, 110, now)
	}
	a.fetchAndCacheDayOpens(context.Background())
	for _, coin := range trackedCoins {
		change, ok := a.priceCache.DayChange(coin.Symbol, now)
		if want := coin.Symbol == "BTCUSDT"; ok != want {
			t.Errorf("%s change known = %v, want %v", coin.Symbol, ok, want)
		}
		if ok && math.Abs(change-10) > 1e-9 {
			t.Errorf("%s change = %v, want 10", coin.Symbol, change)
		}
	}
	if _, ok := a.priceCache.DayChange("BTCUSDT", time.Now().Add(dayOpenFreshnessLimit+time.Minute)); ok {
		t.Error("outdated 24h window is still used")
	}
}

func TestAlertPercentBetween(t *testing.T) {
	for _, tc := range []struct{ base, target, want float64 }{
		{62274, 65388, 5}, {62280, 65388, 4.99}, {62274, 59160, -5}, {62274, 62275, 0.01}, {62274, 62273, -0.01}, {100, 1100, 1000},
	} {
		got, err := alertPercentBetween(tc.base, tc.target)
		if err != nil || math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("percent(%v, %v) = %v, %v; want %v", tc.base, tc.target, got, err, tc.want)
		}
	}
	for _, tc := range [][2]float64{{100, 100}, {100, 1200}, {100, 0.001}, {0, 5}, {100, math.Inf(1)}, {math.NaN(), 5}} {
		if _, err := alertPercentBetween(tc[0], tc[1]); err == nil {
			t.Errorf("accepted %v", tc)
		}
	}
}

func TestTriggeredTextNamesTargetPriceAndHryvnia(t *testing.T) {
	a := newScreenTestApp(time.Now().UTC())
	at := time.Date(2026, time.December, 25, 14, 32, 0, 0, time.UTC)
	rise := plainSpaces(a.priceAlertTriggeredText(priceAlert{Symbol: "BTCUSDT", Lang: "ua", Percent: 4.98, Base: 62280, Target: 65388}, 65412, at))
	if want := "*BTC +5%. Дійшов до $65 388*\n\nЦіна на 25.12 14:32 (Київ): *$65 412*, це 2 991 945 ₴\nКоли алерт ставили, було $62 280.\n\nСтежити далі?"; rise != want {
		t.Errorf("rise:\n%s\nwant:\n%s", rise, want)
	}
	a.priceAlertsEnabled = false
	a.priceCache.StoreAt(uahRateSymbol, 45.74, time.Now().Add(-uahRateFreshnessLimit-time.Minute))
	fall := plainSpaces(a.priceAlertTriggeredText(priceAlert{Symbol: "ETHUSDT", Lang: "ru", Percent: -7.5, Base: 2000, Target: 1850}, 1849, at))
	if want := "*ETH −7.5%. Опустился до $1 850*\n\nЦена на 25.12 14:32 (Киев): *$1 849*\nКогда алерт ставили, было $2 000."; fall != want {
		t.Errorf("fall:\n%s\nwant:\n%s", fall, want)
	}
}

func TestNextAlertPercentStaysUsable(t *testing.T) {
	for percent, want := range map[float64]float64{4.98: 5, -5.02: 5, 0.5: 0.5, -12: 12, 300: 50} {
		if got := nextAlertPercent(percent); got != want {
			t.Errorf("nextAlertPercent(%v) = %v, want %v", percent, got, want)
		}
	}
}
