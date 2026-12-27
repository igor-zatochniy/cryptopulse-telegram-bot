package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	// Стільки запитів inline-режиму обробляємо водночас; зайві Telegram повторить із наступною літерою.
	maxInlineQueries   = 8
	inlineQueryTimeout = 5 * time.Second
)

// shareAlertButton дає переслати другові картку алерта. Якщо inline-режим у BotFather вимкнено, пересилається текст із посиланням.
func (a *App) shareAlertButton(ctx context.Context, job NotificationJob, alert priceAlert) *apptelegram.Button {
	if job.ChatID <= 0 { // У групі картку й так бачать усі.
		return nil
	}
	if a.bot.Self.SupportsInlineQueries {
		return apptelegram.ShareCardButton(job.Lang, job.PriceAlertID)
	}
	link, err := a.friendLink(ctx, job.ChatID, alert.Symbol)
	if err != nil {
		slog.Warn("alert is delivered without share button", "job_id", job.ID, "error", err)
		return nil
	}
	return apptelegram.ShareLinkButton(job.Lang, triggeredHeading(job.Lang, alert), link)
}

// friendLink — запрошення, яке відкриває другові рівні тієї самої монети.
func (a *App) friendLink(ctx context.Context, chatID int64, symbol string) (string, error) {
	code, err := inviteCode(ctx, a.db, chatID)
	return a.startLink(invitePrefix + code + "_" + strings.ToLower(coinLabel(symbol))), err
}

// acceptInlineQuery відповідає одразу, без черги в БД: Telegram чекає лише кілька секунд, а текст запиту зберігати не потрібно.
func (a *App) acceptInlineQuery(ctx context.Context, query *tgbotapi.InlineQuery) {
	a.producerMu.Lock()
	defer a.producerMu.Unlock()
	if a.shuttingDown || a.inlineQueries.Load() >= maxInlineQueries {
		return
	}
	a.inlineQueries.Add(1)
	a.producerWG.Go(func() {
		defer a.inlineQueries.Add(-1)
		queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), inlineQueryTimeout)
		defer cancel()
		if err := a.answerInlineQuery(queryCtx, query); err != nil {
			slog.Warn("inline query is not answered", "error", a.safeTelegramError(err))
		}
	})
}

func (a *App) answerInlineQuery(ctx context.Context, query *tgbotapi.InlineQuery) error {
	results := []map[string]any{}
	if id, ok := apptelegram.ParseShareQuery(query.Query); ok && query.From != nil {
		result, err := a.sharedAlert(ctx, query.From.ID, id)
		if err != nil {
			return err
		}
		if result != nil {
			results = append(results, result)
		}
	}
	encoded, err := json.Marshal(results)
	if err != nil {
		return err
	}
	_, err = a.bot.MakeRequest("answerInlineQuery", tgbotapi.Params{
		"inline_query_id": query.ID, "results": string(encoded), "is_personal": "true", "cache_time": "10",
	})
	return err
}

// sharedAlert — картка спрацювання для друга. Чужий алерт за номером не віддаємо.
func (a *App) sharedAlert(ctx context.Context, chatID, alertID int64) (map[string]any, error) {
	alert := priceAlert{ID: alertID, ChatID: chatID}
	var photo sql.NullString
	err := a.db.QueryRowContext(ctx, `SELECT pa.symbol, pa.change_percent, pa.target_price, nj.language_code, nj.photo_file_id
		FROM price_alerts AS pa JOIN notification_jobs AS nj ON nj.price_alert_id = pa.id
		WHERE pa.id = $1 AND pa.chat_id = $2 AND nj.status = 'sent'`, alertID, chatID).
		Scan(&alert.Symbol, &alert.Percent, &alert.Target, &alert.Lang, &photo)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	link, err := a.friendLink(ctx, chatID, alert.Symbol)
	if err != nil {
		return nil, err
	}
	heading := triggeredHeading(alert.Lang, alert)
	text := "*" + heading + "*\n" + apptelegram.InviteText(alert.Lang, "share_card")
	result := map[string]any{
		"id": strconv.FormatInt(alertID, 10), "reply_markup": apptelegram.FriendKeyboard(alert.Lang, coinLabel(alert.Symbol), link),
	}
	if photo.Valid {
		result["type"], result["photo_file_id"] = "photo", photo.String
		result["caption"], result["parse_mode"] = text, "Markdown"
		return result, nil
	}
	result["type"], result["title"] = "article", heading
	result["input_message_content"] = map[string]string{"message_text": text, "parse_mode": "Markdown"}
	return result, nil
}
