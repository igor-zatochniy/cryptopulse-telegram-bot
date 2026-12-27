package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"unicode/utf16"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// Telegram приймає під фото до 1024 символів у кодуванні UTF-16.
const telegramCaptionLimit = 1024

func fitsCaption(text string) bool { return len(utf16.Encode([]rune(text))) <= telegramCaptionLimit }

// editParams — спільні поля запиту на зміну повідомлення. Запит складаємо самі,
// бо бібліотека приймає в ньому лише власні кнопки, без кольору.
func editParams(chatID int64, messageID int, markup *apptelegram.Keyboard) (tgbotapi.Params, error) {
	params := tgbotapi.Params{"chat_id": strconv.FormatInt(chatID, 10), "message_id": strconv.Itoa(messageID)}
	if markup == nil {
		return params, nil
	}
	return params, params.AddInterface("reply_markup", markup)
}

// sentMessage читає відповідь Telegram на надсилання або зміну повідомлення. Бібліотека губить error_code
// у відповіді на запит із файлом, а без нього заблокований бот виглядав би як тимчасова помилка.
func sentMessage(response *tgbotapi.APIResponse, err error) (tgbotapi.Message, error) {
	if err != nil {
		var telegramErr *tgbotapi.Error
		if errors.As(err, &telegramErr) && telegramErr.Code == 0 && response != nil {
			telegramErr.Code = response.ErrorCode
		}
		return tgbotapi.Message{}, err
	}
	var message tgbotapi.Message
	if err := json.Unmarshal(response.Result, &message); err != nil {
		// Telegram уже прийняв повідомлення: повтор створив би дублікат.
		slog.Warn("Telegram response has no message", "error", err)
	}
	return message, nil
}

// sendCard надсилає картку новим повідомленням або, якщо messageID заданий, ставить її в наявне.
// handled = false означає, що картку показати неможливо й те саме повідомлення треба надіслати текстом.
func (a *App) sendCard(chatID int64, messageID int, card *messageCard, text string, markup *apptelegram.Keyboard) (sent tgbotapi.Message, handled bool, err error) {
	caption := card.Caption
	if caption == "" {
		caption = text
	}
	image, err := a.cardImages.render(card.Card)
	if err != nil || !fitsCaption(caption) {
		slog.Error("price card is replaced with text", "kind", card.Card.Kind, "error", err)
		appmetrics.TelegramSendErrorsTotal.WithLabelValues("card_fallback").Inc()
		return sent, false, nil
	}

	file := tgbotapi.FileBytes{Name: "price.png", Bytes: image}
	if messageID == 0 {
		photo := tgbotapi.NewPhoto(chatID, file)
		photo.Caption, photo.ParseMode = caption, "Markdown"
		photo.DisableNotification = card.silent
		if markup != nil {
			photo.ReplyMarkup = markup
		}
		sent, err = sentMessage(a.bot.Request(photo))
	} else {
		var params tgbotapi.Params
		if params, err = editParams(chatID, messageID, markup); err == nil {
			err = params.AddInterface("media", map[string]string{
				"type": "photo", "media": "attach://photo", "caption": caption, "parse_mode": "Markdown",
			})
		}
		if err != nil {
			return sent, true, err
		}
		sent, err = sentMessage(a.bot.UploadFiles("editMessageMedia", params, []tgbotapi.RequestFile{{Name: "photo", Data: file}}))
	}
	if err == nil || !cardRejected(err, chatID) {
		return sent, true, err
	}
	// Наприклад, у групі заборонено фото: текст усе одно має дійти.
	slog.Warn("Telegram rejected price card; sending text", "chat_id", chatID, "error", a.safeTelegramError(err))
	appmetrics.TelegramSendErrorsTotal.WithLabelValues("card_fallback").Inc()
	return tgbotapi.Message{}, false, nil
}

// cardRejected відрізняє відмову саме для картки від помилок, які текст не виправить.
func cardRejected(err error, chatID int64) bool {
	_, migrated := migratedTelegramChatID(err, chatID)
	return apptelegram.IsRejectedRequest(err) && !migrated &&
		!apptelegram.IsPermanentSendError(err) && !isTelegramMessageNotModified(err)
}
