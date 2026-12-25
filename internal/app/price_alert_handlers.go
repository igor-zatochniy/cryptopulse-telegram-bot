package app

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"strconv"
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
	if len(args) == 1 && args[0] == "list" {
		return a.priceAlertListScreen(ctx, db, chatID, lang)
	}
	if !a.priceAlertsEnabled {
		return alertsDisabledScreen(lang), nil
	}
	symbol := startCoin + "USDT"
	if len(args) > 0 {
		var ok bool
		if symbol, ok = alertSymbol(args[0]); !ok || len(args) > 2 {
			return invalidAlertScreen(lang), nil
		}
	}
	if len(args) == 2 {
		return a.createPercentAlertScreen(ctx, db, updateID, chatID, lang, symbol, args[1])
	}
	return a.alertLevelsScreen(lang, symbol, "", time.Now().UTC()), nil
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

func (a *App) queueReply(ctx context.Context, reply TelegramReply, keyboard *tgbotapi.InlineKeyboardMarkup) {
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
		return a.startScreen(lang, now), nil
	case data == apptelegram.AlertListCallback:
		return a.priceAlertListScreen(ctx, db, chatID, lang)
	case strings.HasPrefix(data, apptelegram.AlertDeletePrefix):
		return a.deletePriceAlertScreen(ctx, db, chatID, lang, strings.TrimPrefix(data, apptelegram.AlertDeletePrefix))
	case strings.HasPrefix(data, apptelegram.AlertUndoPrefix):
		return a.undoPriceAlertScreen(ctx, db, chatID, lang, data)
	case !a.priceAlertsEnabled:
		return alertsDisabledScreen(lang), nil
	case data == apptelegram.AlertMenuCallback:
		return a.alertLevelsScreen(lang, startCoin+"USDT", "", now), nil
	case strings.HasPrefix(data, apptelegram.AlertCoinPrefix):
		if symbol, ok := alertSymbol(strings.TrimPrefix(data, apptelegram.AlertCoinPrefix)); ok {
			return a.alertLevelsScreen(lang, symbol, "", now), nil
		}
	case strings.HasPrefix(data, apptelegram.AlertAddPercentPrefix):
		coin, percent, _ := strings.Cut(strings.TrimPrefix(data, apptelegram.AlertAddPercentPrefix), "_")
		if symbol, ok := alertSymbol(coin); ok {
			return a.createPercentAlertScreen(ctx, db, updateID, chatID, lang, symbol, percent)
		}
	case strings.HasPrefix(data, apptelegram.AlertSetPrefix):
		coin, target, pair, parsed := apptelegram.ParseAlertTargets(data, apptelegram.AlertSetPrefix)
		if symbol, ok := alertSymbol(coin); ok && parsed {
			levels := []alertLevel{{Target: target, Rising: target > pair}}
			return a.createLevelAlertsScreen(ctx, db, updateID, chatID, lang, symbol, levels, pair)
		}
	case strings.HasPrefix(data, apptelegram.AlertBothPrefix):
		coin, up, down, parsed := apptelegram.ParseAlertTargets(data, apptelegram.AlertBothPrefix)
		if symbol, ok := alertSymbol(coin); ok && parsed && up > down {
			levels := []alertLevel{{Target: up, Rising: true}, {Target: down}}
			return a.createLevelAlertsScreen(ctx, db, updateID, chatID, lang, symbol, levels, 0)
		}
	}
	return invalidAlertScreen(lang), nil
}

func invalidAlertScreen(lang string) screen {
	return screen{text: apptelegram.AlertText(lang, "invalid"), keyboard: apptelegram.AlertCanceledKeyboard(lang, startCoin)}
}

// alertProblemScreen пояснює, чому алерт не створено, і залишає кнопку для наступного кроку.
func alertProblemScreen(lang, symbol, problem string) screen {
	reply := screen{text: apptelegram.AlertText(lang, problem), keyboard: apptelegram.AlertCanceledKeyboard(lang, coinLabel(symbol))}
	if problem == "stale" {
		reply.keyboard = apptelegram.AlertRetryKeyboard(lang, coinLabel(symbol))
	}
	return reply
}

func (a *App) createPercentAlertScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, symbol, rawPercent string) (screen, error) {
	percent, err := parseAlertPercent(rawPercent)
	if err != nil {
		return invalidAlertScreen(lang), nil
	}
	alert, problem, err := a.createPriceAlert(ctx, db, updateID, chatID, lang, symbol, percent)
	if err != nil {
		return screen{}, err
	}
	if problem != "" {
		return alertProblemScreen(lang, symbol, problem), nil
	}
	// Симетричний рівень пропонуємо лише для помірних відсотків: −300% не існує.
	pair := 0.0
	if math.Abs(percent) <= 50 {
		levels := alertRange(alert.Base, math.Abs(percent))
		pair = levels.Down
		if percent < 0 {
			pair = levels.Up
		}
	}
	return a.alertCreatedScreen(lang, symbol, []priceAlert{alert}, pair), nil
}

func (a *App) createLevelAlertsScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang, symbol string, levels []alertLevel, pair float64) (screen, error) {
	alerts, problem, err := a.createPriceAlertsAtLevels(ctx, db, updateID, chatID, lang, symbol, levels)
	if err != nil {
		return screen{}, err
	}
	switch problem {
	case "":
		return a.alertCreatedScreen(lang, symbol, alerts, pair), nil
	case "passed":
		entry, _ := a.priceCache.Load(symbol)
		heading := fmt.Sprintf(apptelegram.AlertText(lang, "passed"), coinLabel(symbol),
			apptelegram.FormatUSD(lang, entry.Current), apptelegram.FormatUSD(lang, levels[0].Target))
		return a.alertLevelsScreen(lang, symbol, heading, time.Now().UTC()), nil
	default:
		return alertProblemScreen(lang, symbol, problem), nil
	}
}

func (a *App) deletePriceAlertScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, rawID string) (screen, error) {
	key := "not_found"
	if id, err := strconv.ParseInt(rawID, 10, 64); err == nil && id > 0 {
		canceled, err := a.cancelPriceAlert(ctx, db, chatID, id)
		if err != nil {
			return screen{}, err
		}
		if canceled {
			key = "canceled"
		}
	}
	list, err := a.priceAlertListScreen(ctx, db, chatID, lang)
	if err != nil {
		return screen{}, err
	}
	list.text = apptelegram.AlertText(lang, key) + "\n\n" + list.text
	return list, nil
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
	return a.alertLevelsScreen(lang, coin+"USDT", "*"+apptelegram.AlertText(lang, key)+"*", time.Now().UTC()), nil
}

func (a *App) priceAlertListScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string) (screen, error) {
	alerts, err := a.listPriceAlerts(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	lines := []string{"*" + apptelegram.AlertText(lang, "list") + "*"}
	if len(alerts) == 0 {
		lines = []string{apptelegram.AlertText(lang, "empty")}
	}
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, alert := range alerts {
		state := alert.Status
		if alert.Delivery != "" {
			state = alert.Delivery
		}
		if state == "canceled" {
			state = "canceled_state"
		}
		lines = append(lines, fmt.Sprintf("#%d %s %s: %s → %s (%s)", alert.ID, coinLabel(alert.Symbol),
			apptelegram.FormatAlertPercent(alert.Percent), apptelegram.FormatUSD(lang, alert.Base),
			apptelegram.FormatUSD(lang, alert.Target), apptelegram.AlertText(lang, state)))
		if alert.Status == "active" || alert.Delivery == "pending" || alert.Delivery == "sending" {
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(
				fmt.Sprintf(apptelegram.AlertText(lang, "cancel"), alert.ID),
				fmt.Sprintf("%s%d", apptelegram.AlertDeletePrefix, alert.ID))))
		}
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(apptelegram.AlertText(lang, "btn_pick"), apptelegram.AlertCoinPrefix+startCoin)))
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return screen{text: strings.Join(lines, "\n"), keyboard: &keyboard, ownMessage: true}, nil
}
