package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// Рівень далі ніж у стільки разів від ціни вважаємо помилкою в числі.
const farLevelRatio = 10

// isPrivateText відрізняє текст, написаний боту особисто. У групах бот відповідає лише на команди.
func isPrivateText(message *tgbotapi.Message) bool {
	return message != nil && message.Chat != nil && message.Chat.IsPrivate() && message.Text != "" && !message.IsCommand()
}

// storedTextUpdate лишає від особистого повідомлення тільки потрібне для відповіді: без імені відправника
// й без тексту, у якому немає монети або ціни. Переслане повідомлення — чужі слова, тому алерт воно не ставить.
func storedTextUpdate(update tgbotapi.Update) ([]byte, error) {
	message := update.Message
	text := message.Text
	if _, ok := apptelegram.ParseAlertRequest(text); !ok || message.ForwardDate != 0 {
		text = "?"
	}
	return json.Marshal(tgbotapi.Update{UpdateID: update.UpdateID, Message: &tgbotapi.Message{
		MessageID: message.MessageID, Date: message.Date, Text: text,
		Chat: &tgbotapi.Chat{ID: message.Chat.ID, Type: message.Chat.Type},
	}})
}

// textRequestScreen відповідає на звичайний текст: ставить алерт, показує монету або пояснює, що можна написати.
func (a *App) textRequestScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, text string) (screen, error) {
	now := time.Now().UTC()
	if !a.priceAlertsEnabled {
		return a.startScreen(chatID, lang, now), nil
	}
	request, ok := apptelegram.ParseAlertRequest(text)
	switch {
	case !ok:
		return a.helpScreen(chatID, lang), nil
	case request.Percent != 0:
		return a.createPercentAlertScreen(ctx, db, updateID, chatID, lang, request.Coin+"USDT", request.Percent)
	case len(request.Prices) == 0:
		return a.alertLevelsScreen(chatID, lang, request.Coin+"USDT", "", now), nil
	}

	rate, inHryvnia := 0.0, slices.Clone(request.Prices)
	if request.InUAH {
		if rate, ok = a.uahRate(now); !ok {
			return screen{text: apptelegram.AlertText(lang, "no_uah"), keyboard: apptelegram.HelpKeyboard(lang)}, nil
		}
		for i := range request.Prices {
			request.Prices[i] /= rate
		}
	}
	symbol, target := a.requestedLevel(request)
	if symbol == "" {
		return a.helpScreen(chatID, lang), nil
	}
	entry, ok := a.priceCache.Load(symbol)
	if !ok {
		return alertProblemScreen(lang, symbol, "stale"), nil
	}
	if ratio := target / entry.Current; ratio > farLevelRatio || ratio < 1.0/farLevelRatio {
		heading := fmt.Sprintf(apptelegram.AlertText(lang, "too_far"), apptelegram.FormatUSD(lang, target))
		return a.alertLevelsScreen(chatID, lang, symbol, heading, now), nil
	}
	levels, pair := []alertLevel{{Target: target, Rising: target > entry.Current}}, oppositeLevel(entry.Current, target)
	alerts, problem, err := a.createPriceAlertsAtLevels(ctx, db, updateID, chatID, lang, symbol, levels, 0)
	if err != nil {
		return screen{}, err
	}
	if problem != "" {
		return a.levelProblemScreen(ctx, db, chatID, lang, symbol, problem, levels, pair)
	}
	reply, err := a.confirmAlerts(ctx, db, chatID, lang, symbol, alerts, pair)
	if err == nil && request.InUAH {
		// Показуємо число, яке написала людина, а не перераховане назад з округленого рівня.
		named := slices.MinFunc(inHryvnia, func(x, y float64) int {
			return cmp.Compare(math.Abs(x/rate-target), math.Abs(y/rate-target))
		})
		converted := fmt.Sprintf(apptelegram.AlertText(lang, "uah_level"), apptelegram.FormatUAH(lang, named),
			apptelegram.FormatUAH(lang, rate), apptelegram.FormatUSD(lang, target))
		reply.text = strings.Replace(reply.text, "\n\n", "\n\n"+converted+"\n", 1)
	}
	return reply, err
}

// requestedLevel вибирає монету й те прочитання числа, яке ближче до поточної ціни. Число без монети
// підходить, лише якщо поруч із ним ціна рівно однієї монети.
func (a *App) requestedLevel(request apptelegram.AlertRequest) (string, float64) {
	closest := func(symbol string) (float64, float64) {
		entry, ok := a.priceCache.Load(symbol)
		best, distance := request.Prices[0], math.Inf(1)
		for _, price := range request.Prices {
			if away := math.Abs(math.Log(price / entry.Current)); ok && away < distance {
				best, distance = price, away
			}
		}
		return apptelegram.RoundPrice(best), distance
	}
	if request.Coin != "" {
		symbol := request.Coin + "USDT"
		target, _ := closest(symbol)
		return symbol, target
	}
	symbol, target := "", 0.0
	for _, coin := range apptelegram.AlertCoins {
		if price, distance := closest(coin + "USDT"); distance <= math.Ln2 {
			if symbol != "" {
				return "", 0
			}
			symbol, target = coin+"USDT", price
		}
	}
	return symbol, target
}

// oppositeLevel — рівень на такій самій відстані з іншого боку ціни. Понад 50% його немає: −300% не існує.
func oppositeLevel(base, target float64) float64 {
	if distance := math.Abs(target - base); distance > base*0.5001 {
		return 0
	}
	return apptelegram.RoundPrice(2*base - target)
}

// helpScreen пояснює, що можна написати. У групі бот бачить лише команди.
func (a *App) helpScreen(chatID int64, lang string) screen {
	prefix := ""
	if chatID < 0 {
		prefix = "/alerts "
	}
	level := "55000"
	if entry, ok := a.priceCache.Load(startCoin + "USDT"); ok {
		level = apptelegram.ExampleLevel(entry.Current)
	}
	return screen{
		text: "*" + apptelegram.AlertText(lang, "help") + "*\n" + apptelegram.AlertText(lang, "help_note") + "\n\n" + strings.Join([]string{
			"`" + prefix + "btc " + level + "` " + apptelegram.AlertText(lang, "help_price"),
			"`" + prefix + "eth +5%` " + apptelegram.AlertText(lang, "help_percent"),
			"`" + prefix + "sol` " + apptelegram.AlertText(lang, "help_coin"),
		}, "\n"),
		keyboard: apptelegram.HelpKeyboard(lang),
	}
}
