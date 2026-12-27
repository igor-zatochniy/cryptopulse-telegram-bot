package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// Рівень далі ніж у стільки разів від ціни вважаємо помилкою в числі.
const farLevelRatio = 10

// isPrivateMessage відрізняє написане або надіслане боту особисто. У групах бот відповідає лише на команди.
func isPrivateMessage(message *tgbotapi.Message) bool {
	return message != nil && message.Chat != nil && message.Chat.IsPrivate() && !message.IsCommand() &&
		(message.Text != "" || hasMedia(message))
}

// hasMedia — голосове, стікер, фото тощо. Службові повідомлення, наприклад про закріплення, відповіді не потребують.
func hasMedia(message *tgbotapi.Message) bool {
	return message.Voice != nil || message.Audio != nil || message.Video != nil || message.VideoNote != nil ||
		len(message.Photo) > 0 || message.Sticker != nil || message.Document != nil || message.Animation != nil ||
		message.Location != nil || message.Contact != nil || message.Poll != nil || message.Dice != nil
}

// isPrivateEdit — виправлений текст або команда. Решта змін (наприклад, рух живої геопозиції) нічого не просить.
func isPrivateEdit(message *tgbotapi.Message) bool {
	return message != nil && message.Chat != nil && message.Chat.IsPrivate() && message.Text != ""
}

// withEditedMessage дає обробляти виправлене повідомлення як нове; про виправлення каже непорожній EditedMessage.
func withEditedMessage(update tgbotapi.Update) tgbotapi.Update {
	if update.Message == nil && isPrivateEdit(update.EditedMessage) {
		update.Message = update.EditedMessage
	}
	return update
}

// storedMessageUpdate лишає від особистого повідомлення тільки потрібне для відповіді: без імені відправника, без файлів
// і без тексту, у якому немає монети або ціни. Переслане повідомлення — чужі слова, тому алерт воно не ставить.
func storedMessageUpdate(update tgbotapi.Update) ([]byte, error) {
	message := withEditedMessage(update).Message
	stored := &tgbotapi.Message{
		MessageID: message.MessageID, Date: message.Date, Text: "?",
		Chat: &tgbotapi.Chat{ID: message.Chat.ID, Type: message.Chat.Type},
	}
	_, understood := apptelegram.ParseAlertRequest(message.Text)
	understood = understood || len(apptelegram.ParseAlertRequests(message.Text)) > 0
	keyword := apptelegram.ParseKeyword(message.Text)
	switch coin := apptelegram.UnknownCoin(message.Text); {
	case message.Text == "":
		stored.Text, stored.Voice = "", &tgbotapi.Voice{} // Який саме файл надіслали, для відповіді неважливо.
	case message.ForwardDate != 0:
	case keyword != "":
		stored.Text = string(keyword)
	case understood:
		stored.Text = message.Text
	case coin != "":
		stored.Text = coin
	}
	if update.Message == nil {
		return json.Marshal(tgbotapi.Update{UpdateID: update.UpdateID, EditedMessage: stored})
	}
	return json.Marshal(tgbotapi.Update{UpdateID: update.UpdateID, Message: stored})
}

// textRequestScreen відповідає на звичайний текст: ставить алерт, показує монету або пояснює, що можна написати.
func (a *App) textRequestScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, text string) (screen, error) {
	now := time.Now().UTC()
	switch keyword := apptelegram.ParseKeyword(text); {
	case keyword == apptelegram.KeywordStop:
		return a.stopScreen(ctx, db, chatID, lang)
	case keyword == apptelegram.KeywordAlerts:
		return a.myAlertsScreen(ctx, db, chatID, lang, 0, "")
	case keyword == apptelegram.KeywordPrice, !a.priceAlertsEnabled:
		return a.startScreen(chatID, lang, now), nil
	}
	if requests := apptelegram.ParseAlertRequests(text); len(requests) > 0 {
		return a.severalRequestsScreen(ctx, db, updateID, chatID, lang, requests)
	}
	request, ok := apptelegram.ParseAlertRequest(text)
	unclear := a.helpScreen(chatID, lang, "help")
	if coin := apptelegram.UnknownCoin(text); coin != "" {
		unclear = unknownCoinScreen(lang, coin)
	}
	switch {
	case !ok:
		return unclear, nil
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
		return unclear, nil
	}
	entry, ok := a.priceCache.Load(symbol)
	if !ok {
		return alertProblemScreen(lang, symbol, "stale"), nil
	}
	if ratio := target / entry.Current; ratio > farLevelRatio || ratio < 1.0/farLevelRatio {
		return a.farLevelScreen(chatID, lang, symbol, target, now), nil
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

// farLevelScreen: рівень так далеко, що це радше помилка в числі.
func (a *App) farLevelScreen(chatID int64, lang, symbol string, target float64, now time.Time) screen {
	heading := fmt.Sprintf(apptelegram.AlertText(lang, "too_far"), apptelegram.FormatUSD(lang, target))
	return a.alertLevelsScreen(chatID, lang, symbol, heading, now)
}

// unknownCoinScreen каже, що за цією монетою бот не стежить, і дає вибрати з наявних. Порожній coin — назву не впізнано.
func unknownCoinScreen(lang, coin string) screen {
	heading := apptelegram.AlertText(lang, "other_coins")
	if coin != "" {
		heading = fmt.Sprintf(apptelegram.AlertText(lang, "other_coin"), coin)
	}
	return screen{
		text: "*" + heading + "*\n" + apptelegram.AlertText(lang, "pick_coin"), keyboard: apptelegram.AlertCoinsKeyboard(lang),
	}
}

// replaceEditedAlerts прибирає алерти, які поставила попередня редакція повідомлення, щойно нова поставила свій.
func (a *App) replaceEditedAlerts(ctx context.Context, db databaseExecutor, updateID, chatID int64, messageID int) (bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT pa.id FROM price_alerts AS pa JOIN telegram_updates AS u ON u.update_id = pa.source_update_id
		WHERE pa.chat_id = $1 AND pa.status = 'active' AND u.chat_id = $1 AND u.update_id <> $2
		AND COALESCE(u.payload->'message', u.payload->'edited_message')->>'message_id' = $3::text
		AND EXISTS (SELECT 1 FROM price_alerts WHERE chat_id = $1 AND source_update_id = $2)`,
		chatID, updateID, strconv.Itoa(messageID))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return false, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, err
	}
	for _, id := range ids {
		if _, err := a.cancelPriceAlert(ctx, db, chatID, id); err != nil {
			return false, err
		}
	}
	return len(ids) > 0, nil
}

// helpScreen пояснює, що можна написати; heading — ключ заголовка. У групі бот бачить лише команди.
func (a *App) helpScreen(chatID int64, lang, heading string) screen {
	prefix := ""
	if chatID < 0 {
		prefix = "/alerts "
	}
	level := "55000"
	if entry, ok := a.priceCache.Load(startCoin + "USDT"); ok {
		level = apptelegram.ExampleLevel(entry.Current)
	}
	return screen{
		text: "*" + apptelegram.AlertText(lang, heading) + "*\n" + apptelegram.AlertText(lang, "help_note") + "\n\n" + strings.Join([]string{
			"`" + prefix + "btc " + level + "` " + apptelegram.AlertText(lang, "help_price"),
			"`" + prefix + "eth +5%` " + apptelegram.AlertText(lang, "help_percent"),
			"`" + prefix + "sol` " + apptelegram.AlertText(lang, "help_coin"),
		}, "\n"),
		keyboard: apptelegram.HelpKeyboard(lang),
	}
}
