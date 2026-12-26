package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func newRateTestApp(t *testing.T, respond quoteTransport) *App {
	t.Helper()
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	return &App{
		priceCache: &PriceCache{store: make(map[string]PriceEntry)}, kyivLoc: kyiv, httpClient: &http.Client{Transport: respond},
	}
}

func TestNBURateIsRequestedForKyivDate(t *testing.T) {
	a := newRateTestApp(t, func(request *http.Request) string {
		query := request.URL.Query()
		if request.URL.Host != "bank.gov.ua" || query.Get("valcode") != "USD" || !query.Has("json") {
			t.Errorf("unexpected request %s", request.URL)
		}
		if query.Get("date") != "20261226" {
			t.Errorf("date = %q, want the Kyiv day", query.Get("date"))
		}
		return `[{"r030":840,"txt":"Долар США","rate":44.9557,"cc":"USD","exchangedate":"26.12.2026","special":"N"}]`
	})
	// За Києвом уже настало 26 грудня.
	rate, err := a.fetchNBURate(context.Background(), time.Date(2026, time.December, 25, 22, 30, 0, 0, time.UTC))
	if err != nil || rate != 44.9557 {
		t.Fatalf("rate = %v, %v", rate, err)
	}
}

func TestNBURateRejectsUnexpectedAnswers(t *testing.T) {
	var body string
	a := newRateTestApp(t, func(*http.Request) string { return body })
	valid := `[{"rate":44.9557,"cc":"USD","exchangedate":"25.12.2026"}]`
	for name, invalid := range map[string]string{
		"empty":          `[ ]`,
		"not json":       `<html></html>`,
		"other currency": strings.Replace(valid, "USD", "EUR", 1),
		"other date":     strings.Replace(valid, "25.12", "28.12", 1),
		"zero":           strings.Replace(valid, "44.9557", "0", 1),
	} {
		body = invalid
		if rate, err := a.fetchNBURate(context.Background(), time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)); err == nil {
			t.Errorf("%s accepted: %v", name, rate)
		}
	}
}

func TestUAHRateIsRefreshedAtKyivMidnightAndExpires(t *testing.T) {
	a := newRateTestApp(t, nil)
	stored := time.Date(2026, time.December, 25, 21, 55, 0, 0, time.UTC)
	if a.uahRateIsCurrent(stored) {
		t.Error("missing rate is current")
	}
	a.priceCache.StoreAt(uahRateSymbol, 44.9557, stored)
	for _, tc := range []struct {
		after          time.Duration
		current, known bool
	}{
		{4 * time.Minute, true, true},
		{6 * time.Minute, false, true}, // Настала північ за Києвом.
		{uahRateFreshnessLimit, false, true},
		{uahRateFreshnessLimit + time.Second, false, false},
	} {
		now := stored.Add(tc.after)
		if got := a.uahRateIsCurrent(now); got != tc.current {
			t.Errorf("after %s current = %v, want %v", tc.after, got, tc.current)
		}
		if _, got := a.uahRate(now); got != tc.known {
			t.Errorf("after %s known = %v, want %v", tc.after, got, tc.known)
		}
	}
	a.priceCache.StoreAt(uahRateSymbol, 44.9557, stored.Add(-time.Hour))
	if a.uahRateIsCurrent(stored) {
		t.Error("rate is not refreshed during the day")
	}
}

func TestStartCardShowsOfficialDollarRate(t *testing.T) {
	now := time.Now().UTC()
	a := newCardTestApp(now)
	quotes := a.startScreen(1, "ua", now).card.Card.Quotes
	if last := quotes[len(quotes)-1]; last.Coin != "USD" || !last.InUAH || last.Price != 45.74 || last.Change != nil {
		t.Errorf("dollar quote: %+v", last)
	}
	delete(a.priceCache.store, uahRateSymbol)
	card := a.startScreen(1, "ua", now).card.Card
	if card.UAHRate != 0 || len(card.Quotes) != len(quotes)-1 {
		t.Errorf("card without a rate: rate %v, %d quotes", card.UAHRate, len(card.Quotes))
	}
}

func TestLevelsHintNamesSelectedCoin(t *testing.T) {
	now := time.Now().UTC()
	a := newScreenTestApp(now)
	for _, lang := range []string{"ua", "en", "ru"} {
		if got := a.alertLevelsScreen(1, lang, "ETHUSDT", "", now).text; !strings.Contains(got, "`eth 1900`") || !strings.Contains(got, "`eth +7.5%`") {
			t.Errorf("%s hint:\n%s", lang, got)
		}
		// У групі бот бачить лише команди.
		if got := a.alertLevelsScreen(-1, lang, "ETHUSDT", "", now).text; !strings.Contains(got, "`/alerts ETH +7.5`") || strings.Contains(got, "`eth ") {
			t.Errorf("%s group hint:\n%s", lang, got)
		}
		if got := a.startScreen(-1, lang, now).text; strings.Contains(got, "`btc ") {
			t.Errorf("%s group start:\n%s", lang, got)
		}
	}
}
