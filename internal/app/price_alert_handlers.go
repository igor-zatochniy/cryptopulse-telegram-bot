package app

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func alertsDisabledScreen(lang string) screen {
	return screen{text: apptelegram.AlertText(lang, "disabled"), keyboard: apptelegram.AlertListKeyboard(lang)}
}

func (a *App) handlePriceAlertCommand(ctx context.Context, db databaseExecutor, update tgbotapi.Update, lang string) error {
	args := strings.Fields(update.Message.CommandArguments())
	reply, err := a.priceAlertCommandScreen(ctx, db, int64(update.UpdateID), update.Message.Chat.ID, lang, args)
	if err != nil {
		return err
	}
	a.sendScreen(ctx, update.Message.Chat.ID, reply)
	return nil
}

func (a *App) priceAlertCommandScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang string, args []string) (screen, error) {
	if len(args) == 0 || (len(args) == 1 && args[0] == "list") {
		return a.myAlertsScreen(ctx, db, chatID, lang, 0, "")
	}
	if !a.priceAlertsEnabled {
		return alertsDisabledScreen(lang), nil
	}
	symbol, known := alertSymbol(args[0])
	if known && len(args) == 1 {
		return a.alertLevelsScreen(chatID, lang, symbol, "", time.Now().UTC()), nil
	}
	if known && len(args) == 2 {
		if percent, err := parseAlertPercent(args[1]); err == nil {
			return a.createPercentAlertScreen(ctx, db, updateID, chatID, lang, symbol, percent)
		}
	}
	text := strings.Join(args, " ")
	if _, understood := apptelegram.ParseAlertRequest(text); understood || len(apptelegram.ParseAlertRequests(text)) > 0 {
		return a.textRequestScreen(ctx, db, updateID, chatID, lang, text)
	}
	if known {
		return a.helpScreen(chatID, lang, "unclear"), nil
	}
	return unknownCoinScreen(lang, apptelegram.UnknownCoin(text)), nil
}

func (a *App) handlePriceAlertCallback(ctx context.Context, db databaseExecutor, update tgbotapi.Update, lang string) error {
	callback := update.CallbackQuery
	defer a.acknowledgeCallback(ctx, callback.ID)
	reply, err := a.priceAlertCallbackScreen(ctx, db, int64(update.UpdateID), callback.Message.Chat.ID, lang, callback.Data)
	if err != nil {
		return err
	}
	a.replaceScreen(ctx, callback.Message, reply)
	return nil
}

// replaceScreen показує відповідь на місці повідомлення з кнопкою. Недоступне для редагування повідомлення
// Telegram передає з нульовою датою; тоді надсилаємо нове.
func (a *App) replaceScreen(ctx context.Context, message *tgbotapi.Message, reply screen) {
	photo := len(message.Photo) > 0
	underPhoto := photo && reply.card == nil
	if message.MessageID <= 0 || message.Date <= 0 || (underPhoto && (reply.ownMessage || !fitsCaption(reply.text))) {
		a.sendScreen(ctx, message.Chat.ID, reply)
		return
	}
	a.queueReply(ctx, TelegramReply{
		Operation: telegramReplyEditMessage, ChatID: message.Chat.ID, MessageID: message.MessageID,
		Text: reply.text, Card: reply.card.encode(), PhotoMessage: photo,
	}, reply.keyboard)
}

func (a *App) sendScreen(ctx context.Context, chatID int64, reply screen) {
	a.queueReply(ctx, TelegramReply{
		Operation: telegramReplySendMessage, ChatID: chatID, Text: reply.text, Card: reply.card.encode(),
	}, reply.keyboard)
}

func (a *App) queueReply(ctx context.Context, reply TelegramReply, keyboard *apptelegram.Keyboard) {
	encodedMarkup, err := encodeTelegramReplyMarkup(keyboard)
	reply.ReplyMarkup = encodedMarkup
	if collector := telegramReplyCollectorFromContext(ctx); collector != nil {
		if err != nil {
			collector.setError(err)
			return
		}
		collector.add(reply)
		return
	}
	if err == nil {
		_, err = a.sendTelegramReply(TelegramReplyJob{
			Operation: reply.Operation, ChatID: reply.ChatID, MessageID: reply.MessageID, Text: reply.Text,
			ReplyMarkup: sql.NullString{String: encodedMarkup, Valid: encodedMarkup != ""},
			Card:        reply.Card, PhotoMessage: reply.PhotoMessage,
		})
	}
	if err != nil {
		appmetrics.TelegramSendErrorsTotal.WithLabelValues("interactive_message").Inc()
		slog.Error("failed to send screen", "chat_id", reply.ChatID, "error", a.safeTelegramError(err))
	}
}

func (a *App) priceAlertCallbackScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, data string) (screen, error) {
	now := time.Now().UTC()
	switch {
	case data == apptelegram.AlertHomeCallback:
		return a.startScreen(chatID, lang, now), nil
	case data == apptelegram.AlertListCallback:
		return a.myAlertsScreen(ctx, db, chatID, lang, 0, "")
	case strings.HasPrefix(data, apptelegram.AlertDeletePrefix):
		return a.removePriceAlertScreen(ctx, db, chatID, lang, strings.TrimPrefix(data, apptelegram.AlertDeletePrefix))
	case strings.HasPrefix(data, apptelegram.AlertUndoPrefix):
		return a.undoPriceAlertScreen(ctx, db, chatID, lang, data)
	case !a.priceAlertsEnabled:
		return alertsDisabledScreen(lang), nil
	case strings.HasPrefix(data, apptelegram.AlertRestorePrefix):
		return a.restorePriceAlertScreen(ctx, db, chatID, lang, strings.TrimPrefix(data, apptelegram.AlertRestorePrefix))
	case data == apptelegram.AlertMenuCallback:
		return a.alertLevelsScreen(chatID, lang, startCoin+"USDT", "", now), nil
	case strings.HasPrefix(data, apptelegram.AlertCoinPrefix):
		if symbol, ok := alertSymbol(strings.TrimPrefix(data, apptelegram.AlertCoinPrefix)); ok {
			return a.alertLevelsScreen(chatID, lang, symbol, "", now), nil
		}
	case strings.HasPrefix(data, apptelegram.AlertAddPercentPrefix):
		coin, rawPercent, _ := strings.Cut(strings.TrimPrefix(data, apptelegram.AlertAddPercentPrefix), "_")
		percent, err := parseAlertPercent(rawPercent)
		if symbol, ok := alertSymbol(coin); ok && err == nil {
			return a.createPercentAlertScreen(ctx, db, updateID, chatID, lang, symbol, percent)
		}
	case strings.HasPrefix(data, apptelegram.AlertSetPrefix):
		coin, target, pair, parsed := apptelegram.ParseAlertTargets(data, apptelegram.AlertSetPrefix)
		if symbol, ok := alertSymbol(coin); ok && parsed {
			levels := []alertLevel{{Target: target, Rising: target > pair}}
			return a.createLevelAlertsScreen(ctx, db, updateID, chatID, lang, symbol, levels, pair, 0)
		}
	case strings.HasPrefix(data, apptelegram.AlertBothPrefix):
		coin, up, down, parsed := apptelegram.ParseAlertTargets(data, apptelegram.AlertBothPrefix)
		if symbol, ok := alertSymbol(coin); ok && parsed && up > down {
			levels := []alertLevel{{Target: up, Rising: true}, {Target: down}}
			return a.createLevelAlertsScreen(ctx, db, updateID, chatID, lang, symbol, levels, 0, 0)
		}
	case strings.HasPrefix(data, apptelegram.AlertAllPrefix):
		if percent, coins, ok := apptelegram.ParseAlertAll(data); ok {
			return a.followAllScreen(ctx, db, updateID, chatID, lang, percent, coins)
		}
	case strings.HasPrefix(data, apptelegram.AlertSwapPrefix):
		id, coin, target, pair, parsed := apptelegram.ParseAlertSwap(data)
		if symbol, ok := alertSymbol(coin); ok && parsed {
			compared := pair
			if entry, found := a.priceCache.Load(symbol); pair == 0 && found {
				compared = entry.Current
			}
			levels := []alertLevel{{Target: target, Rising: target > compared}}
			return a.createLevelAlertsScreen(ctx, db, updateID, chatID, lang, symbol, levels, pair, id)
		}
	}
	return a.helpScreen(chatID, lang, "unclear"), nil
}

// alertProblemScreen пояснює, чому алерт не створено, і залишає кнопку для наступного кроку.
func alertProblemScreen(lang, symbol, problem string) screen {
	reply := screen{text: apptelegram.AlertText(lang, problem), keyboard: apptelegram.AlertCanceledKeyboard(lang, coinLabel(symbol))}
	if problem == "stale" {
		reply.keyboard = apptelegram.AlertRetryKeyboard(lang, coinLabel(symbol))
	}
	return reply
}

func (a *App) createPercentAlertScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, symbol string, percent float64) (screen, error) {
	alert, problem, err := a.createPriceAlert(ctx, db, updateID, chatID, lang, symbol, percent)
	if err != nil {
		return screen{}, err
	}
	pair := oppositeLevel(alert.Base, alert.Target)
	if problem == "invalid" {
		heading := fmt.Sprintf(apptelegram.AlertText(lang, "percent_far"), apptelegram.FormatAlertPercent(percent))
		return a.alertLevelsScreen(chatID, lang, symbol, heading, time.Now().UTC()), nil
	}
	if problem != "" {
		levels := []alertLevel{{Target: apptelegram.RoundPrice(alert.Target), Rising: percent > 0}}
		return a.levelProblemScreen(ctx, db, chatID, lang, symbol, problem, levels, pair)
	}
	return a.confirmAlerts(ctx, db, chatID, lang, symbol, []priceAlert{alert}, pair)
}

func (a *App) createLevelAlertsScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, symbol string, levels []alertLevel, pair float64, replacing int64) (screen, error) {
	alerts, problem, err := a.createPriceAlertsAtLevels(ctx, db, updateID, chatID, lang, symbol, levels, replacing)
	if err != nil {
		return screen{}, err
	}
	if problem != "" {
		return a.levelProblemScreen(ctx, db, chatID, lang, symbol, problem, levels, pair)
	}
	return a.confirmAlerts(ctx, db, chatID, lang, symbol, alerts, pair)
}

func (a *App) levelProblemScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, symbol, problem string, levels []alertLevel, pair float64) (screen, error) {
	switch problem {
	case "passed":
		return a.passedLevelScreen(chatID, lang, symbol, levels[0].Target), nil
	case "invalid":
		return a.farLevelScreen(chatID, lang, symbol, levels[0].Target, time.Now().UTC()), nil
	case "limit":
		return a.limitScreen(ctx, db, chatID, lang, symbol, levels, pair)
	default:
		return alertProblemScreen(lang, symbol, problem), nil
	}
}

// passedLevelScreen пояснює, що ціна вже за рівнем, і пропонує нові.
func (a *App) passedLevelScreen(chatID int64, lang, symbol string, target float64) screen {
	entry, _ := a.priceCache.Load(symbol)
	heading := fmt.Sprintf(apptelegram.AlertText(lang, "passed"), coinLabel(symbol),
		apptelegram.FormatUSD(lang, entry.Current), apptelegram.FormatUSD(lang, target))
	return a.alertLevelsScreen(chatID, lang, symbol, heading, time.Now().UTC())
}

func (a *App) undoPriceAlertScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, data string) (screen, error) {
	coin, ids, ok := apptelegram.ParseAlertUndo(data)
	if symbol, known := alertSymbol(coin); known {
		coin = coinLabel(symbol)
	} else {
		ok = false
	}
	if !ok {
		return screen{text: apptelegram.AlertText(lang, "not_found"), keyboard: apptelegram.AlertListKeyboard(lang)}, nil
	}
	undone := 0
	for _, id := range ids {
		canceled, err := a.cancelPriceAlert(ctx, db, chatID, id)
		if err != nil {
			return screen{}, err
		}
		if canceled {
			undone++
		}
	}
	key := "not_found"
	switch {
	case undone > 1:
		key = "undone_both"
	case undone == 1:
		key = "undone"
	}
	if !a.priceAlertsEnabled {
		return screen{text: apptelegram.AlertText(lang, key), keyboard: apptelegram.AlertListKeyboard(lang)}, nil
	}
	// Одразу показуємо рівні: картка «Стежу за…» після скасування вводила б в оману.
	return a.alertLevelsScreen(chatID, lang, coin+"USDT", "*"+apptelegram.AlertText(lang, key)+"*", time.Now().UTC()), nil
}
