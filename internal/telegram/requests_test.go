package telegram

import (
	"fmt"
	"strings"
	"testing"
)

func describeRequests(requests []AlertRequest) string {
	parts := make([]string, len(requests))
	for i, request := range requests {
		parts[i] = request.Coin
		if request.Unknown {
			parts[i] += "?"
		}
		if request.Percent != 0 {
			parts[i] += fmt.Sprintf(" %+g%%", request.Percent)
		}
		for _, price := range request.Prices {
			parts[i] += fmt.Sprintf(" %.10g", price)
		}
		if request.InUAH {
			parts[i] += " UAH"
		}
	}
	return strings.Join(parts, "; ")
}

func TestParseAlertRequests(t *testing.T) {
	for text, want := range map[string]string{
		"btc 55000, eth 1800":         "BTC 55000; ETH 1800",
		"BTC 55000 ETH 1800":          "BTC 55000; ETH 1800",
		"btc 55000\neth 1800\nsol 70": "BTC 55000; ETH 1800; SOL 70",
		"btc 55 000 і 45 000":         "BTC 55000; BTC 45000",
		"btc 45000-55000":             "BTC 45000; BTC 55000",
		"sol 60-70":                   "SOL 60; SOL 70",
		"sol-60 bnb-500":              "SOL 60; BNB 500",
		"btc між 45k і 55k":           "BTC 45000; BTC 55000",
		"btc +5% -5%":                 "BTC +5%; BTC -5%",
		"btc +5%, -5%":                "BTC +5%; BTC -5%",
		"btc +5%/-5%":                 "BTC +5%; BTC -5%",
		"btc ±5%":                     "BTC +5%; BTC -5%",
		"eth +-7.5":                   "ETH +7.5%; ETH -7.5%",
		"btc і eth -5%":               "BTC -5%; ETH -5%",
		"btc eth sol +10%":            "BTC +10%; ETH +10%; SOL +10%",
		"біткоїн впаде на 5% або виросте на 10%":     "BTC -5%; BTC +10%",
		"btc 5% вниз, eth 5% вверх":                  "BTC -5%; ETH +5%",
		"напиши, коли btc дійде до 55000 і eth 1800": "BTC 55000; ETH 1800",
		"55000 btc, 1800 eth":       "BTC 55000; ETH 1800",
		"-5% btc и eth":             "BTC -5%; ETH -5%",
		"btc 2.5 млн і 2 млн грн":   "BTC 2500000 UAH; BTC 2000000 UAH",
		"btc 2.5 млн грн, eth 1800": "BTC 2500000 UAH; ETH 1800",
		"btc 55000, doge 0.5":       "BTC 55000; DOGE? 0.5",
		"$55000 btc, $1800 eth":     "BTC 55000; ETH 1800",
		"btc 70.000, eth 1.800":     "BTC 70 70000; ETH 1.8 1800",
		"btc 55000":                 "",
		"btc +5%":                   "",
		"btc eth":                   "",
		"btc 55000 eth":             "",
		"55000 45000":               "",
		"купив 2 btc по 50000":      "",
		"продав btc по 50000 і eth по 1800": "",
		"мені 32 роки, btc у мене з 2021":   "",
		"doge 0.5, xrp 3": "",
		"btc 1 2 3 4 5 6": "",
		"":                "",
		"btc 0, eth 0":    "",
		strings.Repeat("btc 55000, eth 1800 ", 20):    "",
		"btc 55000, eth 1800, sol 70, bnb 500, eth 2": "BTC 55000; ETH 1800; SOL 70; BNB 500; ETH 2",
		"btc eth sol +5% -5%":                         "",
	} {
		if got := describeRequests(ParseAlertRequests(text)); got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}

// Повідомлення про один рівень читає лише ParseAlertRequest: два розбори не мають сперечатися.
func TestAlertRequestIsEitherSingleOrSeveral(t *testing.T) {
	for _, text := range []string{"btc 55000", "sol", "eth впаде на 5%", "55000", "btc 2.3 млн грн", "btc -5", "btc 55000, eth 1800", "btc eth +5%"} {
		_, single := ParseAlertRequest(text)
		if several := len(ParseAlertRequests(text)) > 0; single == several {
			t.Errorf("%q: single %v, several %v", text, single, several)
		}
	}
}

func TestParseKeyword(t *testing.T) {
	for text, want := range map[string]Keyword{
		"курс": KeywordPrice, "Курс?": KeywordPrice, "який зараз курс": KeywordPrice, "цена сейчас": KeywordPrice, "price": KeywordPrice, "меню": KeywordPrice, "Start": KeywordPrice,
		"алерти": KeywordAlerts, "мої алерти": KeywordAlerts, "my alerts": KeywordAlerts, "стоп btc": KeywordAlerts, "прибери": "",
		"стоп": KeywordStop, "STOP!": KeywordStop, "відписатись": KeywordStop, "отпишись": KeywordStop, "не пиши мені більше": KeywordStop, "вимкни сповіщення": KeywordStop,
		"вимкни алерти": KeywordAlerts, "пиши мені": "", "курс btc": "", "btc": "", "курс долара у банку": "", "стоп 50000": "", "привіт": "", "": "", "не": "",
	} {
		if got := ParseKeyword(text); got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}
