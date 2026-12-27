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

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

const (
	// alertBurstWindow — алерт, який спрацював невдовзі після попереднього, приходить разом із ним одним повідомленням.
	alertBurstWindow   = 10 * time.Minute
	maxBurstAlerts     = cards.MaxBurst
	burstCollectBudget = 2 * time.Second
)

// alertBurst — алерти чату, які йдуть одним повідомленням.
type alertBurst struct {
	// jobs — завдання, які доставить це повідомлення, крім того, з якого все почалося.
	jobs []NotificationJob
	// alerts — усі рівні повідомлення від першого до останнього.
	alerts []firedLevel
	// replaces — попереднє повідомлення з частиною цих рівнів; 0, якщо його немає.
	replaces int
}

// firedLevel — алерт, ціна й момент його спрацювання.
type firedLevel struct {
	priceAlert
	price float64
	at    time.Time
}

// collectAlertBurst забирає інші готові алерти чату й шукає щойно надіслане повідомлення, яке варто замінити спільним.
// Caller утримує lock чату. Без спільного повідомлення алерт дійде окремо, тому помилка доставку не зупиняє.
func (a *App) collectAlertBurst(ctx context.Context, job NotificationJob) alertBurst {
	dbCtx, cancel := context.WithTimeout(ctx, burstCollectBudget)
	defer cancel()
	burst, err := a.loadAlertBurst(dbCtx, job)
	if err != nil {
		slog.Warn("alerts are delivered separately", "job_id", job.ID, "error", err)
		return alertBurst{}
	}
	return burst
}

func (a *App) loadAlertBurst(ctx context.Context, job NotificationJob) (alertBurst, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return alertBurst{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var burst alertBurst
	if burst.jobs, err = claimOtherAlertJobs(ctx, tx, job); err != nil {
		return alertBurst{}, err
	}
	ids := []int64{job.PriceAlertID}
	for _, other := range burst.jobs {
		ids = append(ids, other.PriceAlertID)
	}
	previous, previousIDs, err := recentAlertMessage(ctx, tx, job.ChatID)
	if err != nil {
		return alertBurst{}, err
	}
	if previous > 0 && len(previousIDs)+len(ids) <= maxBurstAlerts {
		burst.replaces, ids = previous, append(ids, previousIDs...)
	}
	if len(ids) == 1 {
		return alertBurst{}, nil
	}
	if burst.alerts, err = loadFiredLevels(ctx, tx, ids); err != nil {
		return alertBurst{}, err
	}
	if len(burst.alerts) != len(ids) {
		return alertBurst{}, fmt.Errorf("found %d of %d fired alerts", len(burst.alerts), len(ids))
	}
	return burst, tx.Commit()
}

func claimOtherAlertJobs(ctx context.Context, tx databaseExecutor, job NotificationJob) ([]NotificationJob, error) {
	rows, err := tx.QueryContext(ctx, `UPDATE notification_jobs AS nj
		SET status = 'sending', attempts = nj.attempts + 1, claim_token = gen_random_uuid(),
		    claimed_until = NOW() + $1::interval, updated_at = NOW()
		WHERE nj.id IN (
			SELECT id FROM notification_jobs WHERE chat_id = $2 AND id <> $3 AND kind = 'price_alert'
			AND status = 'pending' AND next_attempt_at <= NOW() ORDER BY scheduled_at, id LIMIT $4)
		RETURNING nj.id, nj.chat_id, nj.language_code, nj.message_text, nj.claim_token::text, nj.scheduled_at, nj.attempts, nj.price_alert_id`,
		workers.PostgresInterval(workers.NotificationJobClaimWindow), job.ChatID, job.ID, maxBurstAlerts-1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []NotificationJob
	for rows.Next() {
		other := NotificationJob{Kind: notificationPriceAlert}
		if err := rows.Scan(&other.ID, &other.ChatID, &other.Lang, &other.Text, &other.ClaimToken, &other.ScheduledAt,
			&other.Attempts, &other.PriceAlertID); err != nil {
			return nil, err
		}
		jobs = append(jobs, other)
	}
	return jobs, rows.Err()
}

// recentAlertMessage повертає останнє повідомлення про алерти, якщо воно свіже й на ньому ще нічого не натискали:
// після натискання там уже інший екран.
func recentAlertMessage(ctx context.Context, tx databaseExecutor, chatID int64) (int, []int64, error) {
	rows, err := tx.QueryContext(ctx, `WITH last AS (
			SELECT telegram_message_id AS id FROM notification_jobs
			WHERE chat_id = $1 AND kind = 'price_alert' AND status = 'sent' AND telegram_message_id IS NOT NULL
			AND sent_at > NOW() - $2::interval ORDER BY sent_at DESC, id DESC LIMIT 1
		)
		SELECT last.id, nj.price_alert_id FROM last JOIN notification_jobs AS nj
		ON nj.chat_id = $1 AND nj.kind = 'price_alert' AND nj.telegram_message_id = last.id
		WHERE NOT EXISTS (SELECT 1 FROM telegram_updates AS u WHERE u.chat_id = $1
			AND u.payload->'callback_query'->'message'->>'message_id' = last.id::text)`,
		chatID, workers.PostgresInterval(alertBurstWindow))
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	messageID := 0
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&messageID, &id); err != nil {
			return 0, nil, err
		}
		ids = append(ids, id)
	}
	return messageID, ids, rows.Err()
}

func loadFiredLevels(ctx context.Context, db databaseExecutor, ids []int64) ([]firedLevel, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, chat_id, symbol, change_percent, base_price, target_price, trigger_price, triggered_at
		FROM price_alerts WHERE id = ANY($1::bigint[]) AND trigger_price IS NOT NULL ORDER BY triggered_at, id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var alerts []firedLevel
	for rows.Next() {
		var alert firedLevel
		if err := rows.Scan(&alert.ID, &alert.ChatID, &alert.Symbol, &alert.Percent, &alert.Base, &alert.Target,
			&alert.price, &alert.at); err != nil {
			return nil, err
		}
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

// burstMessage — одне повідомлення про кілька рівнів і кнопки, які продовжують стеження за всіма.
func (a *App) burstMessage(lang string, alerts []firedLevel) screen {
	first, last := alerts[0], alerts[len(alerts)-1]
	rising, falling, coins := 0, 0, []string(nil)
	step := nextAlertPercent(last.Percent)
	card := cards.Card{Kind: cards.Burst, Lang: lang, Time: last.at.In(a.kyivLoc).Format("02.01, 15:04"),
		Minutes: int(math.Ceil(last.at.Sub(first.at).Minutes()))}
	now := time.Now().UTC()
	rate, hasRate := a.uahRate(now)
	if hasRate {
		card.UAHRate = rate
	}
	lines := make([]string, len(alerts))
	known := make(map[string]bool)
	for i, alert := range alerts {
		if alert.Percent > 0 {
			rising++
		} else {
			falling++
		}
		if nextAlertPercent(alert.Percent) != step {
			step = startAlertPercent
		}
		coin := coinLabel(alert.Symbol)
		if !known[coin] {
			known[coin], coins = true, append(coins, coin)
		}
		lines[i] = coin + " " + apptelegram.AlertLevelName(lang, alert.Percent > 0, alert.Target)
		price := apptelegram.FormatUSD(lang, alert.price)
		if hasRate {
			price += fmt.Sprintf(apptelegram.AlertText(lang, "triggered_uah"), apptelegram.FormatUAH(lang, alert.price*rate))
		}
		lines[i] += " · " + fmt.Sprintf(apptelegram.AlertText(lang, "burst_price"), alert.at.In(a.kyivLoc).Format("15:04"), price)
		card.Alerts = append(card.Alerts, cards.Alert{Coin: coin, Price: alert.price, Base: alert.Base, Target: alert.Target,
			Percent: alert.Percent, History: a.priceCache.History(alert.Symbol, now).Day})
	}

	subject := apptelegram.AlertText(lang, "burst_market")
	if len(coins) == 1 {
		subject = coins[0]
	}
	key := "burst_mixed"
	switch {
	case falling == 0:
		key = "burst_up"
	case rising == 0:
		key = "burst_down"
	}
	count := apptelegram.YourLevels(lang, len(alerts))
	heading := subject + " " + apptelegram.AlertText(lang, key) + ": " + count
	if key == "burst_mixed" {
		heading = fmt.Sprintf(apptelegram.AlertText(lang, key), count)
	}
	title := "*" + heading + "*\n" + apptelegram.AlertText(lang, "burst_note")
	ask := ""
	var keyboard *apptelegram.Keyboard
	if a.priceAlertsEnabled {
		ask = "\n\n" + apptelegram.AlertText(lang, "triggered_ask")
		switch {
		case key == "burst_mixed":
			keyboard = apptelegram.BurstMixedKeyboard(lang)
		case len(coins) == 1:
			keyboard = a.triggeredLevelsKeyboard(lang, last.Symbol, last.Percent, last.price, nil)
		default:
			keyboard = apptelegram.BurstKeyboard(lang, rising > 0, step, coins)
		}
	}
	return screen{text: title + "\n\n" + strings.Join(lines, "\n") + ask, keyboard: keyboard, card: a.newCard(card, title+ask)}
}

// replaceAlertMessage прибирає попереднє повідомлення, коли спільне вже дійшло. Спершу запам'ятовуємо нове:
// якщо на цьому місці щось обірветься, у чаті лишаться обидва, але жоден рівень не загубиться.
func (a *App) replaceAlertMessage(ctx context.Context, chatID int64, previous, current int) {
	dbCtx, cancel := finalizationContext(ctx, 5*time.Second)
	defer cancel()
	if _, err := a.db.ExecContext(dbCtx, `UPDATE notification_jobs SET telegram_message_id = $3, updated_at = NOW()
		WHERE chat_id = $1 AND kind = 'price_alert' AND telegram_message_id = $2`, chatID, previous, current); err != nil {
		slog.Warn("previous alert message is kept", "chat_id", chatID, "error", err)
		return
	}
	params := tgbotapi.Params{"chat_id": strconv.FormatInt(chatID, 10), "message_id": strconv.Itoa(previous)}
	if _, err := a.bot.MakeRequest("deleteMessage", params); err != nil {
		slog.Info("previous alert message is not deleted", "chat_id", chatID, "error", a.safeTelegramError(err))
	}
}

// sentPhotoID — картка з повідомлення, яку можна показати ще раз без завантаження.
func sentPhotoID(message tgbotapi.Message) sql.NullString {
	if len(message.Photo) == 0 {
		return sql.NullString{}
	}
	return sql.NullString{String: message.Photo[len(message.Photo)-1].FileID, Valid: true}
}
