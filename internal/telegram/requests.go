package telegram

import (
	"regexp"
	"slices"
	"strings"
)

// Keyword — прохання одним-двома словами, без монети й ціни.
type Keyword string

const (
	KeywordPrice  Keyword = "курс"
	KeywordAlerts Keyword = "алерти"
	KeywordStop   Keyword = "стоп"
)

// Більше рівнів в одному повідомленні — це радше випадковий текст із числами.
const maxAlertRequests = 5

var (
	// bothWaysPattern — «±5%» та «+-5%»: рівень з обох боків ціни.
	bothWaysPattern = regexp.MustCompile(`(?:±|\+/-|\+-)\s*(\d+(?:[.,]\d+)?)(?:\s*%)?`)
	unitPattern     = regexp.MustCompile(`^ ?([%$₴]|\p{L}+)`)

	riseWords = []string{"зрост", "вирос", "вырас", "вгору", "вверх", "вище", "выше", "підн", "подн", "плюс", "дійд", "дойд", "rise", "above", "grow", "reach", "up"}
	// Інші слова, які трапляються в проханні про кілька рівнів. Незнайоме слово означає, що текст про щось інше.
	linkingWords = map[string]bool{
		"і": true, "й": true, "та": true, "и": true, "а": true, "або": true, "чи": true, "или": true, "and": true, "or": true, "also": true,
		"також": true, "также": true, "теж": true, "тоже": true, "ще": true, "еще": true, "ещё": true, "обидва": true, "оба": true, "both": true,
		"до": true, "на": true, "по": true, "при": true, "від": true, "от": true, "між": true, "между": true, "to": true, "at": true, "from": true, "by": true, "between": true,
		"коли": true, "когда": true, "when": true, "якщо": true, "если": true, "if": true, "буде": true, "будет": true, "is": true, "it": true, "the": true,
		"мені": true, "мне": true, "me": true, "please": true, "будь": true, "ласка": true, "пожалуйста": true, "set": true, "add": true, "курс": true,
	}
	linkingPrefixes = []string{"напиш", "повідом", "сообщ", "алерт", "alert", "рівн", "уровн", "level", "цін", "цен", "price", "постав", "дода", "добав"}

	priceWords  = []string{"курс", "цін", "цен", "price", "rate", "скільк", "скольк"}
	alertsWords = []string{"алерт", "alert"}
	stopWords   = []string{"стоп", "stop", "хватит", "досить", "годі", "відпис", "відпиш", "отпис", "отпиш", "unsub", "вимкн", "выключ", "відключ", "отключ", "замовк", "замолч", "mute"}
	menuWords   = map[string]bool{"меню": true, "menu": true, "старт": true, "start": true}
	keywordRest = map[string]bool{
		"зараз": true, "сейчас": true, "now": true, "який": true, "какой": true, "какая": true, "яка": true, "what": true, "is": true, "the": true, "все": true, "всё": true, "all": true,
		"мої": true, "мои": true, "my": true, "покажи": true, "show": true, "мені": true, "мне": true, "me": true, "дай": true, "бот": true, "бота": true, "bot": true,
		"please": true, "будь": true, "ласка": true, "пожалуйста": true, "крипти": true, "крипты": true, "крипта": true, "crypto": true, "коштує": true, "стоит": true,
		"розсилку": true, "рассылку": true, "зведення": true, "сводку": true, "сповіщення": true, "уведомления": true, "повідомлення": true, "сообщения": true,
		"не": true, "мене": true, "меня": true, "більше": true, "больше": true,
	}
	writeWords = []string{"пиш", "писа", "надсил", "присыл", "шли"}
)

// ParseKeyword впізнає прохання показати курс чи алерти або більше не писати. Порожній рядок — такого прохання немає.
func ParseKeyword(text string) Keyword {
	if len([]rune(text)) > maxRequestLength || requestNumberPattern.MatchString(text) {
		return ""
	}
	words := requestWordPattern.FindAllString(strings.ToLower(text), -1)
	refusal := slices.Contains(words, "не")
	var price, alerts, stop, coin bool
	for _, word := range words {
		switch {
		case startsWithAny(word, stopWords), refusal && startsWithAny(word, writeWords):
			stop = true
		case startsWithAny(word, alertsWords):
			alerts = true
		case startsWithAny(word, priceWords), menuWords[word]:
			price = true
		case coinFromWord(word) != "":
			coin = true
		case !keywordRest[word]:
			return ""
		}
	}
	switch {
	case alerts, stop && coin:
		// «Стоп btc» і «вимкни алерти» — про алерти: показуємо, що прибрати, а зведення не чіпаємо.
		return KeywordAlerts
	case stop:
		return KeywordStop
	case price && !coin:
		return KeywordPrice
	}
	return "" // «Курс btc» читає ParseAlertRequest: він показує саме цю монету.
}

// requestedCoin — монета, названа в тексті. unknown — за такою бот не стежить.
type requestedCoin struct {
	start, end int
	name       string
	unknown    bool
}

// ParseAlertRequests читає кілька рівнів з одного повідомлення: «btc 55000, eth 1800», «btc і eth -5%», «sol ±10%».
// Порожній результат означає, що рівнів менше двох або текст не зрозумілий однозначно.
func ParseAlertRequests(text string) []AlertRequest {
	if len([]rune(text)) > maxRequestLength {
		return nil
	}
	text = strings.ToLower(requestSpaces.Replace(text))
	text = bothWaysPattern.ReplaceAllString(text, "+$1% -$1%")
	numbers := requestNumberPattern.FindAllStringIndex(text, -1)
	if len(numbers) == 0 || len(numbers) > maxAlertRequests {
		return nil
	}
	coins, ok := requestedCoins(text)
	if !ok || len(coins) == 0 {
		return nil
	}

	var requests []AlertRequest
	coinFirst, position, current := coins[0].start < numbers[0][0], 0, []requestedCoin(nil)
	for i, number := range numbers {
		end := skipUnits(text, number[1])
		// Монета стоїть перед своїм числом або, якщо повідомлення почалося з числа, після нього.
		from, to := position, number[0]
		if !coinFirst {
			from, to = end, len(text)
			if i+1 < len(numbers) {
				to = numbers[i+1][0]
			}
		}
		if named := coinsBetween(coins, from, to); len(named) > 0 {
			current = named
		} else if !coinFirst {
			return nil
		}
		part := requestPart(text, coins, position, end)
		position = end
		if !coinFirst {
			position = current[len(current)-1].end
		}
		request, ok := ParseAlertRequest(part)
		if !ok || (request.Percent == 0 && len(request.Prices) == 0) {
			return nil
		}
		for _, coin := range current {
			request := request
			request.Coin, request.Unknown, request.Prices = coin.name, coin.unknown, slices.Clone(request.Prices)
			requests = append(requests, request)
		}
	}
	if coinFirst && coins[len(coins)-1].start > numbers[len(numbers)-1][0] {
		return nil // Остання монета лишилася без рівня.
	}
	if len(requests) < 2 || len(requests) > maxAlertRequests || !slices.ContainsFunc(requests, func(r AlertRequest) bool { return !r.Unknown }) {
		return nil
	}
	// «btc 2.3 млн і 2 млн грн»: валюту називають один раз, наприкінці.
	for i := len(requests) - 2; i >= 0; i-- {
		next := requests[i+1]
		requests[i].InUAH = requests[i].InUAH || (next.InUAH && next.Coin == requests[i].Coin && len(requests[i].Prices) > 0)
	}
	return requests
}

// requestedCoins знаходить монети. ok = false, якщо в тексті є слова, не пов'язані з рівнями.
func requestedCoins(text string) (coins []requestedCoin, ok bool) {
	for _, at := range requestWordPattern.FindAllStringIndex(text, -1) {
		word := text[at[0]:at[1]]
		switch known, other := coinFromWord(word), otherCoinFromWord(word); {
		case known != "":
			coins = append(coins, requestedCoin{start: at[0], end: at[1], name: known})
		case linkingWords[word], isUnit(word), startsWithAny(word, linkingPrefixes):
		case other != "":
			coins = append(coins, requestedCoin{start: at[0], end: at[1], name: other, unknown: true})
		default:
			return nil, false
		}
	}
	return coins, true
}

func otherCoinFromWord(word string) string {
	for coin, prefixes := range otherCoinPrefixes {
		if startsWithAny(word, prefixes) {
			return coin
		}
	}
	return otherCoinWords[word]
}

func coinsBetween(coins []requestedCoin, from, to int) []requestedCoin {
	var found []requestedCoin
	for _, coin := range coins {
		if coin.start >= from && coin.end <= to {
			found = append(found, coin)
		}
	}
	return found
}

// requestPart готує один рівень для ParseAlertRequest. Назву монети замінює однаковою: справжню підставляють потім.
func requestPart(text string, coins []requestedCoin, from, to int) string {
	part, position := "", from
	for _, coin := range coinsBetween(coins, from, to) {
		part += text[position:coin.start] + "btc"
		position = coin.end
	}
	part += text[position:to]
	if strings.Contains(part, "btc") {
		return part
	}
	// Дефіс одразу після попереднього числа — це проміжок «45000-55000», а не мінус.
	if strings.HasPrefix(part, "-") && !strings.Contains(part, "%") {
		part = " " + part[1:]
	}
	return "btc " + part
}

// isUnit — слово, яке уточнює число: валюта, множник, відсотки або напрямок.
func isUnit(word string) bool {
	return wordMultiplier(word) > 1 || startsWithAny(word, hryvniaWords) || startsWithAny(word, otherPriceWords) ||
		startsWithAny(word, percentWords) || startsWithAny(word, fallWords) || startsWithAny(word, riseWords)
}

// skipUnits повертає кінець числа разом з одиницями після нього: «2.3 млн грн», «5% вниз».
func skipUnits(text string, end int) int {
	for {
		unit := unitPattern.FindStringSubmatchIndex(text[end:])
		if unit == nil {
			return end
		}
		if word := text[end+unit[2] : end+unit[3]]; !strings.Contains("%$₴", word) && !isUnit(word) {
			return end
		}
		end += unit[1]
	}
}
