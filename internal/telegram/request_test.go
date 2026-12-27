package telegram

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseAlertRequest(t *testing.T) {
	price := func(coin string, prices ...float64) AlertRequest { return AlertRequest{Coin: coin, Prices: prices} }
	percent := func(coin string, value float64) AlertRequest { return AlertRequest{Coin: coin, Percent: value} }
	for text, want := range map[string]AlertRequest{
		"btc 55000": price("BTC", 55000), "BTC55000": price("BTC", 55000), "btc 70к": price("BTC", 70000), "btc 70 k": price("BTC", 70000),
		"биток 70 тыс": price("BTC", 70000), "Біткоїн до 70 000$": price("BTC", 70000), "btc 70\u00a0000": price("BTC", 70000),
		"btc 70.000": price("BTC", 70, 70000), "BTC 49,461": price("BTC", 49.461, 49461), "$BTC $52,500.75": price("BTC", 52500.75),
		"btcusdt 1.250.000": price("BTC", 1250000), "напиши, коли ефір буде 2000": price("ETH", 2000), "eth 1577,5": price("ETH", 1577.5),
		"btc-70000": price("BTC", 70000), "btc - 70000": price("BTC", 70000), "btc -70000": price("BTC", 70000), "сол 55.5": price("SOL", 55.5),
		"bnb 0.5к": price("BNB", 500), "55000": price("", 55000), "55к $": price("", 55000), "до 1700": price("", 1700),
		"btc 2.3 млн грн": {Coin: "BTC", Prices: []float64{2300000}, InUAH: true}, "ефір 70 000 ₴": {Coin: "ETH", Prices: []float64{70000}, InUAH: true},
		"btc +5%": percent("BTC", 5), "btc 5%": percent("BTC", 5), "eth −7.5 %": percent("ETH", -7.5), "eth -10": percent("ETH", -10), "sol +12,345": percent("SOL", 12.35),
		"биток упадет на 5%": percent("BTC", -5), "солана впаде на 3 відсотки": percent("SOL", -3), "btc-5%": percent("BTC", -5), "bnb down 8 percent": percent("BNB", -8),
		"а ефір?": {Coin: "ETH"}, "Solana": {Coin: "SOL"}, "що там з бнб": {Coin: "BNB"},
	} {
		if got, ok := ParseAlertRequest(text); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q = %+v, %t, want %+v", text, got, ok, want)
		}
	}
	for _, text := range []string{
		"", "привіт", "мені 50 років", "о 7:30", "btc 45000 55000", "btc eth 5%", "btc 0", "btc 0%", "+5%", "26.12.2026", "btc 1.25.000",
		"btc 1,25.00.1", "btc 12345678901234567890", "👍", "solid", "btc 55000" + strings.Repeat(" ", maxRequestLength),
	} {
		if got, ok := ParseAlertRequest(text); ok {
			t.Errorf("%q = %+v, want it to be unclear", text, got)
		}
	}
}

func TestExampleLevelIsRound(t *testing.T) {
	for price, want := range map[float64]string{49461: "54000", 1577: "1700", 465.3: "510", 61.05: "67", 0.4: "0.44", 0.95: "1.0"} {
		if got := ExampleLevel(price); got != want {
			t.Errorf("%v = %s, want %s", price, got, want)
		}
	}
}

func TestUnknownCoin(t *testing.T) {
	for text, want := range map[string]string{
		"doge": "DOGE", "Doge 0.5": "DOGE", "скільки коштує ripple": "XRP", "xrp +5%": "XRP", "usdt 45": "USDT", "ton 3$": "TON", "тон": "TON",
		// Збіги зі звичайними словами в реченні — не монети.
		"near me": "", "a link for you": "", "привіт": "", "55000": "", "btc 70000": "", "": "",
	} {
		if got := UnknownCoin(text); got != want {
			t.Errorf("UnknownCoin(%q) = %q, want %q", text, got, want)
		}
	}
	// У черзі зберігається лише назва монети, тому вона має впізнаватися вдруге.
	for coin := range otherCoinPrefixes {
		if got := UnknownCoin(coin); got != coin {
			t.Errorf("stored %q is read as %q", coin, got)
		}
	}
	for _, coin := range otherCoinWords {
		if got := UnknownCoin(coin); got != coin {
			t.Errorf("stored %q is read as %q", coin, got)
		}
	}
}
