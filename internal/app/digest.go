package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	// Якщо сервіс спав у вибраний час, зведення ще має сенс протягом кількох годин; пізніше чекаємо наступного дня.
	digestCatchUpMinutes = 180
	// Попередня версія коду не знає digest_minute і бере інтервал: одне повідомлення на добу.
	digestIntervalMinutes = 24 * 60
	// Скільки перших алертів чату супроводжує пропозиція надсилати ціни щоранку: одне натискання ставить до двох.
	digestOfferAlerts = 2
)

// subscription — налаштування розсилки чату. digestMinute < 0 означає курс за інтервалом.
type subscription struct {
	subscribed   bool
	interval     int
	digestMinute int
	quietNights  bool
}

// digestAlert — алерт чату для зведення: активний або той, що спрацював після попереднього зведення.
type digestAlert struct {
	symbol  string
	percent float64
	target  float64
	firedAt sql.NullTime
}

func (a *App) loadSubscription(ctx context.Context, db databaseExecutor, chatID int64) (subscription, error) {
	var current subscription
	err := db.QueryRowContext(ctx, `SELECT is_subscribed, interval_minutes, COALESCE(digest_minute, -1), quiet_nights
		FROM subscribers WHERE chat_id = $1`, chatID).Scan(&current.subscribed, &current.interval, &current.digestMinute, &current.quietNights)
	if errors.Is(err, sql.ErrNoRows) {
		return subscription{}, nil
	}
	return current, err
}

// subscribe вмикає розсилку. Новий чат починає зі зведення раз на день; збережені раніше налаштування не змінюються.
func (a *App) subscribe(ctx context.Context, db databaseExecutor, chatID int64, lang string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO subscribers (chat_id, interval_minutes, last_sent, language_code, is_subscribed, digest_minute)
		VALUES ($1, $3, NOW(), $2, TRUE, $4)
		ON CONFLICT (chat_id) DO UPDATE SET
			last_sent = CASE WHEN subscribers.is_subscribed OR subscribers.digest_minute IS NULL
				THEN subscribers.last_sent ELSE EXCLUDED.last_sent END,
			language_code = EXCLUDED.language_code,
			is_subscribed = TRUE,
			delivery_suspended_until = NULL`,
		chatID, lang, digestIntervalMinutes, apptelegram.DefaultDigestMinute)
	return err
}

func (a *App) subscriptionScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string) (screen, error) {
	current, err := a.loadSubscription(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	if !current.subscribed {
		return a.subscriptionOffScreen(lang), nil
	}
	return a.scheduleScreen(lang, current, time.Now()), nil
}

func (a *App) scheduleScreen(lang string, current subscription, now time.Time) screen {
	if current.digestMinute < 0 {
		return screen{
			text: "*" + fmt.Sprintf(apptelegram.DigestText(lang, "often"), apptelegram.FormatInterval(lang, current.interval)) + "*\n" +
				apptelegram.DigestText(lang, "often_note"),
			keyboard: apptelegram.ScheduleKeyboard(lang, -1),
		}
	}
	return screen{
		text: "*" + fmt.Sprintf(apptelegram.DigestText(lang, "daily"), apptelegram.FormatDigestMinute(current.digestMinute)) + "*\n" +
			apptelegram.DigestText(lang, "daily_note") + "\n\n" + apptelegram.DigestText(lang, a.nextDigest(current.digestMinute, now)),
		keyboard: apptelegram.ScheduleKeyboard(lang, current.digestMinute),
	}
}

// nextDigest — ключ тексту про те, коли прийде наступне зведення.
func (a *App) nextDigest(minute int, now time.Time) string {
	switch {
	case minute == 0:
		return "next_midnight"
	case a.kyivMinute(now) >= minute:
		return "next_tomorrow"
	default:
		return "next_today"
	}
}

// hoursScreen показує всі години доби; note пояснює, як задати хвилини.
func (a *App) hoursScreen(lang string, current subscription, heading string) screen {
	return screen{
		text:     "*" + apptelegram.DigestText(lang, heading) + "*\n" + apptelegram.DigestText(lang, heading+"_note"),
		keyboard: apptelegram.HoursKeyboard(lang, current.digestMinute),
	}
}

func (a *App) subscriptionOffScreen(lang string) screen {
	text := "*" + apptelegram.DigestText(lang, "off") + "*"
	if a.priceAlertsEnabled {
		text += "\n" + apptelegram.DigestText(lang, "off_note")
	}
	return screen{text: text, keyboard: apptelegram.DigestOffKeyboard(lang, a.priceAlertsEnabled)}
}

// kyivMinute — хвилина доби за Києвом.
func (a *App) kyivMinute(at time.Time) int {
	local := at.In(a.kyivLoc)
	return local.Hour()*60 + local.Minute()
}

// kyivClockChange повертає момент останнього переведення годинника і скільки секунд додати до часу перед ним,
// щоб порівнювати його з новішим за показами годинника.
func (a *App) kyivClockChange(at time.Time) (time.Time, int) {
	local := at.In(a.kyivLoc)
	changed, _ := local.ZoneBounds()
	if changed.IsZero() {
		return time.Unix(0, 0).UTC(), 0
	}
	_, before := changed.Add(-time.Second).Zone()
	_, after := local.Zone()
	return changed.UTC(), before - after
}

func (a *App) handleDigestCallback(ctx context.Context, db databaseExecutor, query *tgbotapi.CallbackQuery, lang string) error {
	chatID := query.Message.Chat.ID
	reply, err := a.digestCallbackScreen(ctx, db, chatID, lang, query.Data)
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("update_digest", "error").Inc()
		slog.Error("failed to update scheduled summary", "chat_id", chatID, "error", err)
		return err
	}
	a.acknowledgeCallback(ctx, query.ID)
	if reply.text != "" {
		a.replaceScreen(ctx, query.Message, reply)
	}
	return nil
}

func (a *App) digestCallbackScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, data string) (screen, error) {
	switch {
	case data == apptelegram.DigestOffCallback:
		if err := a.unsubscribe(ctx, db, chatID); err != nil {
			return screen{}, err
		}
	case data == apptelegram.DigestOnCallback:
		if err := a.subscribe(ctx, db, chatID, lang); err != nil {
			return screen{}, err
		}
	case data == apptelegram.DigestAcceptCallback:
		return a.acceptDigestScreen(ctx, db, chatID, lang)
	case data == apptelegram.DigestHoursCallback, data == apptelegram.DigestOftenCallback:
		current, err := a.loadSubscription(ctx, db, chatID)
		if err != nil {
			return screen{}, err
		}
		if current.subscribed && data == apptelegram.DigestHoursCallback {
			return a.hoursScreen(lang, current, "hours"), nil
		}
		if current.subscribed {
			return screen{text: apptelegram.Text(lang, "interval_m"), keyboard: apptelegram.IntervalMenuKeyboard(lang)}, nil
		}
	case strings.HasPrefix(data, apptelegram.DigestTimePrefix):
		minute, ok := digestMinuteFromCallback(data)
		if !ok {
			slog.Warn("scheduled summary time is not allowed", "chat_id", chatID, "payload", data)
			return screen{}, nil
		}
		if err := a.setDigestMinute(ctx, db, chatID, minute); err != nil {
			return screen{}, err
		}
	case data != apptelegram.DigestMenuCallback:
		return screen{}, nil
	}
	return a.subscriptionScreen(ctx, db, chatID, lang)
}

// acceptDigestScreen вмикає ціни щоранку після згоди під новим алертом. Чинну розсилку не змінює:
// кнопка могла лишитися в давньому повідомленні.
func (a *App) acceptDigestScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string) (screen, error) {
	current, err := a.loadSubscription(ctx, db, chatID)
	if err == nil && !current.subscribed {
		if err = a.subscribe(ctx, db, chatID, lang); err == nil {
			err = a.setDigestMinute(ctx, db, chatID, apptelegram.DefaultDigestMinute)
		}
		current.digestMinute = apptelegram.DefaultDigestMinute
	}
	if err != nil {
		return screen{}, err
	}
	now := time.Now()
	if current.digestMinute < 0 {
		return a.scheduleScreen(lang, current, now), nil
	}
	return screen{
		text: "*" + fmt.Sprintf(apptelegram.DigestText(lang, "daily"), apptelegram.FormatDigestMinute(current.digestMinute)) + "*\n" +
			apptelegram.DigestText(lang, "accepted_note") + " " + apptelegram.DigestText(lang, a.nextDigest(current.digestMinute, now)),
		keyboard: apptelegram.DigestAcceptedKeyboard(lang),
	}, nil
}

// shouldOfferDigest: питаємо лише про перші алерти чату без розсилки, щоб не повторювати запитання щоразу.
func shouldOfferDigest(ctx context.Context, db databaseExecutor, chatID int64) (bool, error) {
	if chatID < 0 {
		return false, nil
	}
	var offer bool
	err := db.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM subscribers WHERE chat_id = $1 AND is_subscribed)
		AND (SELECT count(*) FROM price_alerts WHERE chat_id = $1) <= $2`, chatID, digestOfferAlerts).Scan(&offer)
	return offer, err
}

// scheduleCommandScreen відповідає на /interval і /time; аргумент задає точний час зведення.
func (a *App) scheduleCommandScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, argument string) (screen, error) {
	minute, ok := apptelegram.ParseDigestTime(argument)
	if ok {
		// Хто сам написав час, той хоче отримувати зведення, навіть якщо раніше його вимкнув.
		if err := a.subscribe(ctx, db, chatID, lang); err != nil {
			return screen{}, err
		}
		if err := a.setDigestMinute(ctx, db, chatID, minute); err != nil {
			return screen{}, err
		}
	}
	if ok || argument == "" {
		return a.subscriptionScreen(ctx, db, chatID, lang)
	}
	current, err := a.loadSubscription(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	if !current.subscribed {
		return screen{
			text:     "*" + apptelegram.DigestText(lang, "bad_time") + "*\n" + apptelegram.DigestText(lang, "bad_time_off"),
			keyboard: apptelegram.DigestOffKeyboard(lang, a.priceAlertsEnabled),
		}, nil
	}
	return a.hoursScreen(lang, current, "bad_time"), nil
}

// setDigestMinute, як і вибір інтервалу, не вмикає вимкнену розсилку: старі кнопки не скасовують новішу відписку.
func (a *App) setDigestMinute(ctx context.Context, db databaseExecutor, chatID int64, minute int) error {
	_, err := db.ExecContext(ctx, `UPDATE subscribers SET digest_minute = $2, interval_minutes = $3, last_sent = NOW()
		WHERE chat_id = $1 AND is_subscribed = TRUE`, chatID, minute, digestIntervalMinutes)
	return err
}

func digestMinuteFromCallback(data string) (int, bool) {
	minute, err := strconv.Atoi(strings.TrimPrefix(data, apptelegram.DigestTimePrefix))
	return minute, err == nil && apptelegram.AllowedDigestMinute(minute)
}

// pricesFresh каже, чи є свіжі ціни всіх монет: без них зведення чекає наступного виклику cron.
func (a *App) pricesFresh(now time.Time) bool {
	for _, coin := range trackedCoins {
		entry, ok := a.priceCache.Load(coin.Symbol)
		if !ok || entry.UpdatedAt.IsZero() || priceAge(now, entry.UpdatedAt) > priceFreshnessLimit {
			return false
		}
	}
	return true
}

// loadDigestAlerts одним запитом повертає алерти всіх чатів пачки.
func (a *App) loadDigestAlerts(ctx context.Context, db databaseExecutor, chatIDs []int64) (map[int64][]digestAlert, error) {
	if len(chatIDs) == 0 || !a.priceAlertsEnabled {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT pa.chat_id, pa.symbol, pa.change_percent, pa.target_price,
			CASE WHEN pa.status = 'triggered' THEN pa.triggered_at END
		FROM price_alerts AS pa JOIN subscribers AS s ON s.chat_id = pa.chat_id
		WHERE pa.chat_id = ANY($1) AND (pa.status = 'active'
			OR (pa.status = 'triggered' AND pa.triggered_at > GREATEST(s.last_sent, NOW() - INTERVAL '1 day')))
		ORDER BY pa.chat_id, pa.triggered_at, pa.id`, chatIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	alerts := make(map[int64][]digestAlert)
	for rows.Next() {
		var chatID int64
		var alert digestAlert
		if err := rows.Scan(&chatID, &alert.symbol, &alert.percent, &alert.target, &alert.firedAt); err != nil {
			return nil, err
		}
		alerts[chatID] = append(alerts[chatID], alert)
	}
	return alerts, rows.Err()
}

// digestScreen — зведення раз на день: що сталося, ціни й найближчий рівень.
func (a *App) digestScreen(lang string, alerts []digestAlert, now time.Time) screen {
	return a.pricesScreen(lang, alerts, apptelegram.DigestText(lang, "footer"), now)
}

// intervalScreen — те саме за інтервалом. Про спрацювання не нагадуємо: алерт щойно приходив окремо.
func (a *App) intervalScreen(lang string, interval int, alerts []digestAlert, now time.Time) screen {
	if !a.pricesFresh(time.Now().UTC()) {
		// Застарілі ціни картка показала б як свіжі, а текст про них попереджає.
		return screen{text: fmt.Sprintf(apptelegram.Text(lang, "alert_hdr"), a.formatScheduledNotificationTime(now)) +
			"\n\n" + a.getFormattedPricesFromCache(lang)}
	}
	active := slices.DeleteFunc(slices.Clone(alerts), func(alert digestAlert) bool { return alert.firedAt.Valid })
	return a.pricesScreen(lang, active, fmt.Sprintf(apptelegram.DigestText(lang, "often"), apptelegram.FormatInterval(lang, interval)), now)
}

func (a *App) pricesScreen(lang string, alerts []digestAlert, note string, now time.Time) screen {
	heading := "*" + a.digestHeading(lang, alerts, now) + "*"
	details := ""
	if a.priceAlertsEnabled {
		details = a.nearestLevelText(lang, alerts)
	}
	footer := "_" + note + "_"
	caption := heading + "\n"
	if details != "" {
		caption += details + "\n"
	}
	text := heading + "\n\n" + a.getFormattedPricesFromCache(lang) + "\n\n"
	if details != "" {
		text += details + "\n"
	}
	return screen{
		text:     text + footer,
		keyboard: apptelegram.DigestKeyboard(lang, a.priceAlertsEnabled),
		card:     a.digestCard(lang, caption+"\n"+footer, now),
	}
}

func (a *App) digestHeading(lang string, alerts []digestAlert, now time.Time) string {
	var fired []digestAlert
	var coins []string
	hour := now.In(a.kyivLoc).Hour()
	night := hour >= 5 && hour < 12 // Зведення опівночі розповідає про день, що минув.
	for _, alert := range alerts {
		if !alert.firedAt.Valid {
			continue
		}
		fired = append(fired, alert)
		if coin := coinLabel(alert.symbol); !slices.Contains(coins, coin) {
			coins = append(coins, coin)
		}
		if hour := alert.firedAt.Time.In(a.kyivLoc).Hour(); hour >= 8 && hour < 22 {
			night = false
		}
	}
	when := apptelegram.DigestText(lang, "day")
	if night {
		when = apptelegram.DigestText(lang, "night")
	}
	switch len(fired) {
	case 0:
	case 1:
		return fmt.Sprintf(apptelegram.DigestText(lang, "reached"), when, coins[0], apptelegram.FormatUSD(lang, fired[0].target))
	default:
		return fmt.Sprintf(apptelegram.DigestText(lang, "reached_many"), when, strings.Join(coins, ", "))
	}

	change, ok := a.priceCache.DayChange(startCoin+"USDT", now)
	switch {
	case !ok:
		return fmt.Sprintf(apptelegram.DigestText(lang, "title"), now.In(a.kyivLoc).Format("15:04"))
	case math.Abs(change) < 0.1:
		return fmt.Sprintf(apptelegram.DigestText(lang, "flat"), startCoin)
	case change > 0:
		return fmt.Sprintf(apptelegram.DigestText(lang, "rose"), startCoin, apptelegram.FormatDistance(change))
	default:
		return fmt.Sprintf(apptelegram.DigestText(lang, "fell"), startCoin, apptelegram.FormatDistance(change))
	}
}

func (a *App) nearestLevelText(lang string, alerts []digestAlert) string {
	best, nearest := math.Inf(1), digestAlert{}
	for _, alert := range alerts {
		entry, ok := a.priceCache.Load(alert.symbol)
		if alert.firedAt.Valid || !ok {
			continue
		}
		if left := math.Abs(alert.target/entry.Current-1) * 100; left < best {
			best, nearest = left, alert
		}
	}
	if nearest.symbol == "" {
		return apptelegram.DigestText(lang, "no_alerts")
	}
	level := coinLabel(nearest.symbol) + " " + apptelegram.AlertLevelName(lang, nearest.percent > 0, nearest.target)
	return fmt.Sprintf(apptelegram.DigestText(lang, "nearest"), level, apptelegram.FormatDistance(best))
}

func (a *App) digestCard(lang, caption string, now time.Time) *messageCard {
	local := now.In(a.kyivLoc)
	card := cards.Card{
		Kind: cards.Digest, Lang: lang, Time: local.Format("15:04"), Date: apptelegram.FormatDay(lang, local.Day(), int(local.Month())),
	}
	for _, coin := range trackedCoins {
		entry, ok := a.priceCache.Load(coin.Symbol)
		if !ok {
			return nil
		}
		quote := cards.Quote{Coin: coin.Label, Price: entry.Current}
		if change, ok := a.priceCache.DayChange(coin.Symbol, now); ok {
			quote.Change = &change
		}
		card.Quotes = append(card.Quotes, quote)
	}
	if rate, ok := a.uahRate(now); ok {
		card.UAHRate = rate
		card.Quotes = append(card.Quotes, cards.Quote{Coin: uahRateLabel, Price: rate, InUAH: true})
	}
	return a.newCard(card, caption)
}
