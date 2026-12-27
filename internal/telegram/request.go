package telegram

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// AlertRequest — прохання, написане звичайним текстом: «btc 70к», «ефір впаде на 5%», «55000».
type AlertRequest struct {
	// Coin порожній, якщо людина написала лише ціну.
	Coin string
	// Unknown — за цією монетою бот не стежить; буває лише серед кількох рівнів.
	Unknown bool
	// Percent — рух від поточної ціни; 0, якщо задано ціну або названо тільки монету.
	Percent float64
	// Prices — усі прочитання числа: 70.000 — це 70 або 70 000. Потрібне вибирають за поточною ціною.
	Prices []float64
	// InUAH — ціну названо в гривнях.
	InUAH bool
}

const maxRequestLength = 200

var (
	requestWordPattern   = regexp.MustCompile(`\p{L}+`)
	requestNumberPattern = regexp.MustCompile(`(\d{1,3}(?: \d{3})+|\d+)((?:[.,]\d+)*)`)
	requestSpaces        = strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\u2009", " ", "\n", " ", "\t", " ", "−", "-", "–", "-", "—", "-")

	// Початки слів покривають відмінки: біток, бітка, біткоїну.
	coinWordPrefixes = map[string][]string{
		"BTC": {"btc", "bitc", "битк", "бітк", "биток", "біток", "бтц"},
		"ETH": {"eth", "ефір", "эфир", "єфір", "етер", "етх"},
		"SOL": {"solan", "solusd", "солан"},
		"BNB": {"bnb", "бнб"},
	}
	coinWords = map[string]string{"sol": "SOL", "сол": "SOL"}

	// Монети, за якими бот не стежить: людині кажемо про це прямо. Ці слова однозначні в будь-якому реченні.
	otherCoinPrefixes = map[string][]string{
		"XRP": {"xrp", "ripple", "ріпл", "рипл"}, "DOGE": {"doge", "доге", "додж"}, "ADA": {"cardano", "кардано"},
		"TON": {"toncoin", "тонкоин", "тонкоїн"}, "TRX": {"trx", "tron"}, "LTC": {"ltc", "litecoin", "лайтко"}, "AVAX": {"avax", "avalanche"},
		"DOT": {"polkadot"}, "LINK": {"chainlink"}, "SHIB": {"shib", "шиба"}, "PEPE": {"pepe", "пепе"}, "BCH": {"bch"},
		"XLM": {"xlm"}, "XMR": {"xmr", "monero", "монеро"}, "HBAR": {"hbar"}, "USDT": {"usdt", "tether", "юсдт"}, "USDC": {"usdc"},
	}
	// А ці збігаються зі звичайними словами, тому рахуються, лише коли іншої назви в повідомленні немає.
	otherCoinWords = map[string]string{
		"ada": "ADA", "ton": "TON", "тон": "TON", "трон": "TRX", "dot": "DOT", "link": "LINK", "near": "NEAR", "uni": "UNI",
		"atom": "ATOM", "apt": "APT", "arb": "ARB", "op": "OP", "sui": "SUI", "etc": "ETC", "fil": "FIL", "pol": "POL",
		"matic": "POL", "icp": "ICP", "vet": "VET", "kas": "KAS", "wld": "WLD", "дож": "DOGE",
	}
	fallWords       = []string{"впад", "впас", "упад", "упас", "пада", "зниз", "сниз", "нижч", "ниже", "вниз", "мінус", "минус", "fall", "drop", "down", "below"}
	percentWords    = []string{"відсот", "процент", "percent"}
	hryvniaWords    = []string{"грн", "грив", "uah"}
	otherPriceWords = []string{"usd", "дол", "бакс"}
	thousandWords   = []string{"тис", "тыс", "тищ", "тыщ"}
	millionWords    = []string{"млн", "mln", "мільйон", "миллион", "million"}
)

// ParseAlertRequest читає монету й рівень зі звичайного тексту. ok = false, якщо прохання не зрозуміле однозначно.
func ParseAlertRequest(text string) (request AlertRequest, ok bool) {
	if len([]rune(text)) > maxRequestLength {
		return AlertRequest{}, false
	}
	text = strings.ToLower(requestSpaces.Replace(text))
	words := requestWordPattern.FindAllString(text, -1)
	numbers := requestNumberPattern.FindAllStringSubmatchIndex(text, -1)
	if len(numbers) > 1 {
		return AlertRequest{}, false
	}

	falling, onlyPrice := false, true
	request.InUAH = strings.Contains(text, "₴")
	for _, word := range words {
		if coin := coinFromWord(word); coin != "" {
			if request.Coin != "" && request.Coin != coin {
				return AlertRequest{}, false
			}
			request.Coin = coin
			continue
		}
		request.InUAH = request.InUAH || startsWithAny(word, hryvniaWords)
		falling = falling || startsWithAny(word, fallWords)
		if !startsWithAny(word, hryvniaWords) && !startsWithAny(word, otherPriceWords) && wordMultiplier(word) == 1 && word != "до" && word != "to" {
			onlyPrice = false
		}
	}
	// Число без монети розуміємо лише тоді, коли в повідомленні більше нічого немає: «мені 50 років» — не ціна.
	if request.Coin == "" && (len(numbers) == 0 || !onlyPrice) {
		return AlertRequest{}, false
	}
	if len(numbers) == 0 {
		return AlertRequest{Coin: request.Coin}, true
	}

	number := numbers[0]
	request.Prices = numberReadings(strings.ReplaceAll(text[number[2]:number[3]], " ", ""), text[number[4]:number[5]])
	if len(request.Prices) == 0 || request.Prices[0] == 0 {
		return AlertRequest{}, false
	}
	after := strings.TrimPrefix(text[number[1]:], " ")
	unit := ""
	if found := requestWordPattern.FindStringIndex(after); found != nil && found[0] == 0 {
		unit = after[:found[1]]
	}
	hasPercent := strings.HasPrefix(after, "%") || startsWithAny(unit, percentWords)
	sign := numberSign(text[:number[0]], hasPercent)
	multiplier := wordMultiplier(unit)
	if hasPercent || (sign != 0 && multiplier == 1 && !request.InUAH && request.Prices[0] <= 1000) {
		request.Percent = math.Round(request.Prices[0]*100) / 100
		if sign < 0 || (sign == 0 && falling) {
			request.Percent = -request.Percent
		}
		request.Prices, request.InUAH = nil, false
		return request, request.Coin != "" && request.Percent != 0
	}
	for i := range request.Prices {
		request.Prices[i] *= multiplier
	}
	return request, true
}

// UnknownCoin називає монету з тексту, за якою бот не стежить; порожній рядок, якщо такої немає.
func UnknownCoin(text string) string {
	if len([]rune(text)) > maxRequestLength {
		return ""
	}
	found, only := "", true
	for _, word := range requestWordPattern.FindAllString(strings.ToLower(text), -1) {
		for coin, prefixes := range otherCoinPrefixes {
			if startsWithAny(word, prefixes) {
				return coin
			}
		}
		switch coin := otherCoinWords[word]; {
		case coin != "" && (found == "" || found == coin):
			found = coin
		case startsWithAny(word, hryvniaWords), startsWithAny(word, otherPriceWords), wordMultiplier(word) > 1:
		default:
			only = false
		}
	}
	if !only {
		return ""
	}
	return found
}

// numberSign повертає знак перед числом. Дефіс після слова — це тире: «btc-70000».
func numberSign(before string, hasPercent bool) int {
	switch {
	case strings.HasSuffix(before, "+"):
		return 1
	case before == "-" || strings.HasSuffix(before, " -") || (hasPercent && strings.HasSuffix(before, "-")):
		return -1
	}
	return 0
}

// numberReadings читає число з крапками й комами: 1 577.50, 70,000 або 1.250.000.
func numberReadings(whole, tail string) []float64 {
	if len(whole)+len(tail) > 16 {
		return nil
	}
	var separators, groups []string
	for tail != "" {
		end := strings.IndexAny(tail[1:], ".,") + 1
		if end == 0 {
			end = len(tail)
		}
		separators, groups = append(separators, tail[:1]), append(groups, tail[1:end])
		tail = tail[end:]
	}
	parse := func(raw string) float64 {
		value, _ := strconv.ParseFloat(raw, 64)
		return value
	}
	last := len(groups) - 1
	if last < 0 {
		return []float64{parse(whole)}
	}
	// Усі групи, крім останньої, — тисячі; остання може бути дробом.
	thousands := whole
	for i, group := range groups[:last] {
		if len(group) != 3 || separators[i] != separators[0] {
			return nil
		}
		thousands += group
	}
	decimal, joined := parse(thousands+"."+groups[last]), parse(thousands+groups[last])
	switch {
	case last > 0 && separators[last] != separators[0]:
		return []float64{decimal}
	case last > 0:
		if len(groups[last]) != 3 {
			return nil
		}
		return []float64{joined}
	case len(groups[0]) == 3 && len(whole) <= 3 && whole != "0":
		return []float64{decimal, joined}
	default:
		return []float64{decimal}
	}
}

func coinFromWord(word string) string {
	if coin := coinWords[word]; coin != "" {
		return coin
	}
	for coin, prefixes := range coinWordPrefixes {
		if startsWithAny(word, prefixes) {
			return coin
		}
	}
	return ""
}

func wordMultiplier(word string) float64 {
	switch {
	case word == "k", word == "к", startsWithAny(word, thousandWords):
		return 1e3
	case word == "m", word == "м", startsWithAny(word, millionWords):
		return 1e6
	}
	return 1
}

func startsWithAny(word string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(word, prefix) {
			return true
		}
	}
	return false
}

// ExampleLevel — круглий рівень трохи вище ціни для підказки, як написати свій: 49 461 → 54000.
func ExampleLevel(price float64) string {
	price *= 1.1
	scale := math.Pow10(int(math.Floor(math.Log10(price))) - 1)
	return strconv.FormatFloat(math.Round(price/scale)*scale, 'f', max(0, -int(math.Round(math.Log10(scale)))), 64)
}
