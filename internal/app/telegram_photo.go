package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"unicode/utf16"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// Telegram приймає під фото до 1024 символів у кодуванні UTF-16.
const telegramCaptionLimit = 1024

func fitsCaption(text string) bool { return len(utf16.Encode([]rune(text))) <= telegramCaptionLimit }

// requestMessage надсилає запит із файлом. Бібліотека губить error_code в multipart-відповіді,
// а без нього заблокований бот виглядав би як тимчасова помилка, тому повертаємо код із самої відповіді.
func (a *App) requestMessage(request tgbotapi.Chattable) (int, error) {
	response, err := a.bot.Request(request)
	if err != nil {
		var telegramErr *tgbotapi.Error
		if errors.As(err, &telegramErr) && telegramErr.Code == 0 && response != nil {
			telegramErr.Code = response.ErrorCode
		}
		return 0, err
	}
	var message tgbotapi.Message
	if err := json.Unmarshal(response.Result, &message); err != nil {
		// Telegram уже прийняв повідомлення: повтор створив би дублікат.
		slog.Warn("Telegram photo response has no message", "error", err)
	}
	return message.MessageID, nil
}

// sendCard надсилає картку новим повідомленням або, якщо messageID заданий, ставить її в наявне.
// handled = false означає, що картку показати неможливо й те саме повідомлення треба надіслати текстом.
func (a *App) sendCard(chatID int64, messageID int, card *messageCard, text string, markup *tgbotapi.InlineKeyboardMarkup) (sentID int, handled bool, err error) {
	caption := card.Caption
	if caption == "" {
		caption = text
	}
	image, err := a.cardImages.render(card.Card)
	if err != nil || !fitsCaption(caption) {
		slog.Error("price card is replaced with text", "kind", card.Card.Kind, "error", err)
		appmetrics.TelegramSendErrorsTotal.WithLabelValues("card_fallback").Inc()
		return 0, false, nil
	}

	file := tgbotapi.FileBytes{Name: "price.png", Bytes: image}
	var request tgbotapi.Chattable
	if messageID == 0 {
		photo := tgbotapi.NewPhoto(chatID, file)
		photo.Caption, photo.ParseMode = caption, "Markdown"
		photo.DisableNotification = card.silent
		if markup != nil {
			photo.ReplyMarkup = markup
		}
		request = photo
	} else {
		media := tgbotapi.NewInputMediaPhoto(file)
		media.Caption, media.ParseMode = caption, "Markdown"
		request = tgbotapi.EditMessageMediaConfig{
			BaseEdit: tgbotapi.BaseEdit{ChatID: chatID, MessageID: messageID, ReplyMarkup: markup},
			Media:    media,
		}
	}
	sentID, err = a.requestMessage(request)
	if err == nil || !cardRejected(err, chatID) {
		return sentID, true, err
	}
	// Наприклад, у групі заборонено фото: текст усе одно має дійти.
	slog.Warn("Telegram rejected price card; sending text", "chat_id", chatID, "error", a.safeTelegramError(err))
	appmetrics.TelegramSendErrorsTotal.WithLabelValues("card_fallback").Inc()
	return 0, false, nil
}

// cardRejected відрізняє відмову саме для картки від помилок, які текст не виправить.
func cardRejected(err error, chatID int64) bool {
	_, migrated := migratedTelegramChatID(err, chatID)
	return apptelegram.IsRejectedRequest(err) && !migrated &&
		!apptelegram.IsPermanentSendError(err) && !isTelegramMessageNotModified(err)
}
