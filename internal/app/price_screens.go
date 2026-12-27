package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	startCoin         = "BTC"
	startAlertPercent = 5.0
)

var alertLevelPercents = []float64{5, 10, 20}

// screen — текст разом із кнопками; той самий екран можна надіслати або показати на місці попереднього.
type screen struct {
	text     string
	keyboard *apptelegram.Keyboard
	// card замінює текст малюнком; text лишається запасним варіантом.
	card *messageCard
	// ownMessage — довгий екран, який не показуємо під чужою карткою, а надсилаємо окремо.
	ownMessage bool
}

// alertRange рахує рівні від поточної ціни й округлює їх так, як вони виглядатимуть на кнопках.
func alertRange(price, percent float64) apptelegram.AlertRange {
	return apptelegram.AlertRange{
		Percent: percent,
		Up:      apptelegram.RoundPrice(price * (100 + percent) / 100),
		Down:    apptelegram.RoundPrice(price * (100 - percent) / 100),
	}
}

func coinLabel(symbol string) string {
	return strings.TrimSuffix(symbol, "USDT")
}

// startScreen — перше повідомлення бота: ціна зараз і алерт одним натисканням.
func (a *App) startScreen(chatID int64, lang string, now time.Time) screen {
	entry, ok := a.priceCache.Load(startCoin + "USDT")
	if !ok {
		keyboard := apptelegram.RefreshKeyboard(lang)
		if a.priceAlertsEnabled {
			keyboard = apptelegram.AlertHomeKeyboard(lang)
		}
		return screen{
			text:     apptelegram.Text(lang, "start_wait"),
			keyboard: keyboard,
		}
	}

	oldest := entry.UpdatedAt
	lines := []string{"*" + fmt.Sprintf(apptelegram.Text(lang, "start_now"), startCoin, apptelegram.FormatUSD(lang, entry.Current)) + "*"}
	var details []string
	if rate, ok := a.uahRate(now); ok {
		details = append(details, apptelegram.FormatUAH(lang, entry.Current*rate))
	}
	if change, ok := a.priceCache.DayChange(startCoin+"USDT", now); ok {
		details = append(details, fmt.Sprintf(apptelegram.Text(lang, "start_day"), apptelegram.FormatChange(change)))
	}
	if len(details) > 0 {
		lines = append(lines, strings.Join(details, " · "))
	}
	lines = append(lines, "")
	for _, coin := range apptelegram.AlertCoins {
		other, ok := a.priceCache.Load(coin + "USDT")
		if coin == startCoin || !ok {
			continue
		}
		if other.UpdatedAt.Before(oldest) {
			oldest = other.UpdatedAt
		}
		line := coin + " " + apptelegram.FormatUSD(lang, other.Current)
		if change, ok := a.priceCache.DayChange(coin+"USDT", now); ok {
			line += " · " + apptelegram.FormatChange(change)
		}
		lines = append(lines, line)
	}
	lines = append(lines, a.priceTimeLines(lang, oldest, now)...)
	if !a.priceAlertsEnabled {
		return screen{text: strings.Join(lines, "\n"), keyboard: apptelegram.RefreshKeyboard(lang)}
	}

	levels := alertRange(entry.Current, startAlertPercent)
	ask := "*" + fmt.Sprintf(apptelegram.Text(lang, "start_ask"), startCoin, "5%") + "*"
	// Ціни й рівні вже намальовані на картці, тому підпис — лише пропозиція.
	caption := []string{ask}
	lines = append(lines, "", ask,
		apptelegram.AlertLevelName(lang, true, levels.Up)+" · "+apptelegram.AlertLevelName(lang, false, levels.Down))
	if chatID > 0 {
		own := fmt.Sprintf(apptelegram.Text(lang, "start_own"), apptelegram.ExampleLevel(entry.Current))
		caption, lines = append(caption, own), append(lines, own)
	}
	if oldest.IsZero() || priceAge(now, oldest) > priceFreshnessLimit {
		caption = append(caption, "", apptelegram.Text(lang, "stale_data"))
	}
	return screen{
		text:     strings.Join(lines, "\n"),
		keyboard: apptelegram.StartAlertKeyboard(lang, startCoin, levels),
		card:     a.startCard(lang, levels, strings.Join(caption, "\n"), now),
	}
}

// priceTimeLines показує час даних і попереджає, якщо вони застаріли.
func (a *App) priceTimeLines(lang string, updatedAt, now time.Time) []string {
	if updatedAt.IsZero() {
		return []string{apptelegram.Text(lang, "stale_data")}
	}
	lines := []string{fmt.Sprintf(apptelegram.Text(lang, "price_data_time"), updatedAt.In(a.kyivLoc).Format("15:04:05"))}
	if priceAge(now, updatedAt) > priceFreshnessLimit {
		lines = append(lines, apptelegram.Text(lang, "stale_data"))
	}
	return lines
}

// alertLevelsScreen — вибір монети й рівня. heading замінює заголовок, коли треба пояснити, чому вибір показано знову.
func (a *App) alertLevelsScreen(chatID int64, lang, symbol, heading string, now time.Time) screen {
	coin := coinLabel(symbol)
	entry, ok := a.priceCache.Load(symbol)
	if !ok {
		return screen{text: apptelegram.AlertText(lang, "stale"), keyboard: apptelegram.AlertRetryKeyboard(lang, coin)}
	}
	if heading == "" {
		heading = "*" + apptelegram.AlertText(lang, "menu") + "*"
	}
	current := fmt.Sprintf(apptelegram.AlertText(lang, "menu_now"), coin, "*"+apptelegram.FormatUSD(lang, entry.Current)+"*")
	if rate, ok := a.uahRate(now); ok {
		current += " · " + apptelegram.FormatUAH(lang, entry.Current*rate)
	}
	lines := append([]string{heading, "", current}, a.priceTimeLines(lang, entry.UpdatedAt, now)...)
	hint := fmt.Sprintf(apptelegram.AlertText(lang, "menu_custom"), coin)
	if chatID > 0 { // У групах бот бачить лише команди.
		name := strings.ToLower(coin)
		hint = fmt.Sprintf(apptelegram.AlertText(lang, "menu_text"), name, apptelegram.ExampleLevel(entry.Current), name)
	}
	lines = append(lines, "", hint)

	ranges := make([]apptelegram.AlertRange, len(alertLevelPercents))
	for i, percent := range alertLevelPercents {
		ranges[i] = alertRange(entry.Current, percent)
	}
	// Ціна й рівні вже намальовані на картці, тому підпис короткий: екран вміщується на телефоні.
	caption := heading + "\n" + hint
	if chatID > 0 {
		caption = heading + "\n" + fmt.Sprintf(apptelegram.AlertText(lang, "menu_own"), strings.ToLower(coin), apptelegram.ExampleLevel(entry.Current))
	}
	if entry.UpdatedAt.IsZero() || priceAge(now, entry.UpdatedAt) > priceFreshnessLimit {
		caption += "\n\n" + apptelegram.Text(lang, "stale_data")
	}
	return screen{
		text:     strings.Join(lines, "\n"),
		keyboard: apptelegram.AlertLevelsKeyboard(lang, coin, ranges),
		card:     a.levelsCard(lang, symbol, entry.Current, ranges, caption, now),
	}
}

func (a *App) confirmAlerts(ctx context.Context, db databaseExecutor, chatID int64, lang, symbol string, alerts []priceAlert, pair float64) (screen, error) {
	offerDigest, err := shouldOfferDigest(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	return a.alertCreatedScreen(lang, symbol, alerts, pair, offerDigest), nil
}

// alertCreatedScreen підтверджує створення й пропонує один наступний крок.
// pair — рівень з іншого боку ціни, який ще можна додати; 0, якщо його немає.
func (a *App) alertCreatedScreen(lang, symbol string, alerts []priceAlert, pair float64, offerDigest bool) screen {
	coin := coinLabel(symbol)
	created := alerts[0]
	// Скасувати можна лише те, що поставив цей запит: алерт, який стояв раніше, кнопка не чіпає.
	var ids []int64
	for _, alert := range alerts {
		if !alert.Kept {
			ids = append(ids, alert.ID)
		}
	}
	heading := "done"
	if len(ids) == 0 {
		heading = "already"
	}

	var watching string
	switch {
	case len(alerts) > 1:
		up, down := max(alerts[0].Target, alerts[1].Target), min(alerts[0].Target, alerts[1].Target)
		watching = fmt.Sprintf(apptelegram.AlertText(lang, "watch_both"), coin,
			apptelegram.FormatUSD(lang, up), apptelegram.FormatUSD(lang, down))
		if usuallyTakesDays(alerts) {
			watching += " " + apptelegram.AlertText(lang, "watch_soon")
		}
	case created.Percent > 0:
		watching = fmt.Sprintf(apptelegram.AlertText(lang, "watch_up"), coin, apptelegram.FormatUSD(lang, created.Target))
	default:
		watching = fmt.Sprintf(apptelegram.AlertText(lang, "watch_down"), coin, apptelegram.FormatUSD(lang, created.Target))
	}
	lines := []string{"*" + apptelegram.AlertText(lang, heading) + "*", "", watching}

	var card *messageCard
	if entry, ok := a.priceCache.Load(symbol); ok {
		card = a.watchingCard(lang, symbol, entry.Current, alerts, time.Now().UTC())
		// Рівень, який ціна вже пройшла, не пропонуємо.
		if pair > 0 && (pair > entry.Current) != (pair > created.Target) {
			pair = 0
		}
	}
	if len(alerts) > 1 {
		pair = 0
	}
	switch {
	case pair > created.Target:
		lines = append(lines, "", apptelegram.AlertText(lang, "ask_up"))
	case pair > 0:
		lines = append(lines, "", apptelegram.AlertText(lang, "ask_down"))
	case offerDigest:
		lines = append(lines, "", apptelegram.DigestText(lang, "offer"))
	}
	return screen{
		text:     strings.Join(lines, "\n"),
		keyboard: apptelegram.AlertCreatedKeyboard(lang, coin, ids, created.Target, pair, offerDigest),
		card:     card,
	}
}

// usuallyTakesDays: за останній рік BTC, ETH, SOL і BNB проходили 5% в один із боків за 2–5 днів (медіана).
// Для інших відстаней строк інший, тому про нього не кажемо.
func usuallyTakesDays(alerts []priceAlert) bool {
	return !slices.ContainsFunc(alerts, func(alert priceAlert) bool {
		distance := math.Abs(alert.Percent)
		return distance < 4 || distance > 6
	})
}
