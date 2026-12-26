package app

import (
	"fmt"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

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
	keyboard *tgbotapi.InlineKeyboardMarkup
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
			text:     apptelegram.Text(lang, "start_wait") + "\n\n" + apptelegram.Text(lang, "start_more"),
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
	updated := a.priceTimeLines(lang, oldest, now)
	lines = append(lines, updated...)
	more := []string{"", apptelegram.Text(lang, "start_more")}
	if !a.priceAlertsEnabled {
		return screen{text: strings.Join(append(lines, more...), "\n"), keyboard: apptelegram.RefreshKeyboard(lang)}
	}

	offer := []string{
		"*" + fmt.Sprintf(apptelegram.Text(lang, "start_ask"), startCoin, "5%") + "*",
		apptelegram.Text(lang, "start_poll"),
	}
	if chatID > 0 {
		offer = append(offer, fmt.Sprintf(apptelegram.Text(lang, "start_own"), apptelegram.ExampleLevel(entry.Current)))
	}
	lines = append(append(append(lines, ""), offer...), more...)
	levels := alertRange(entry.Current, startAlertPercent)
	// Ціни вже намальовані на картці, тому підпис починається з пропозиції.
	caption := append(append(append(offer, ""), updated...), more...)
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
	return screen{
		text:     strings.Join(lines, "\n"),
		keyboard: apptelegram.AlertLevelsKeyboard(lang, coin, ranges),
		card:     a.levelsCard(lang, symbol, entry.Current, ranges, now),
	}
}

// alertCreatedScreen підтверджує створення. pair — рівень з іншого боку ціни, який ще можна додати; 0, якщо його немає.
func (a *App) alertCreatedScreen(lang, symbol string, alerts []priceAlert, pair float64) screen {
	coin := coinLabel(symbol)
	created := alerts[0]
	ids := make([]int64, len(alerts))
	for i, alert := range alerts {
		ids[i] = alert.ID
	}

	lines := []string{"*" + apptelegram.AlertText(lang, "done") + "*", ""}
	switch {
	case len(alerts) > 1:
		up, down := max(alerts[0].Target, alerts[1].Target), min(alerts[0].Target, alerts[1].Target)
		lines = append(lines, fmt.Sprintf(apptelegram.AlertText(lang, "watch_both"), coin,
			apptelegram.FormatUSD(lang, up), apptelegram.FormatUSD(lang, down)))
	case created.Percent > 0:
		lines = append(lines, fmt.Sprintf(apptelegram.AlertText(lang, "watch_up"), coin, apptelegram.FormatUSD(lang, created.Target)))
	default:
		lines = append(lines, fmt.Sprintf(apptelegram.AlertText(lang, "watch_down"), coin, apptelegram.FormatUSD(lang, created.Target)))
	}
	var card *messageCard
	if entry, ok := a.priceCache.Load(symbol); ok {
		card = a.watchingCard(lang, symbol, entry.Current, alerts, time.Now().UTC())
		lines = append(lines, fmt.Sprintf(apptelegram.AlertText(lang, "watch_now"), apptelegram.FormatUSD(lang, entry.Current)))
		// Рівень, який ціна вже пройшла, не пропонуємо.
		if pair > 0 && (pair > entry.Current) != (pair > created.Target) {
			pair = 0
		}
	}
	if len(alerts) > 1 {
		pair = 0
	}
	if pair > 0 {
		ask := "ask_down"
		if pair > created.Target {
			ask = "ask_up"
		}
		lines = append(lines, "", apptelegram.AlertText(lang, ask))
	}
	return screen{
		text:     strings.Join(lines, "\n"),
		keyboard: apptelegram.AlertCreatedKeyboard(lang, coin, ids, created.Target, pair),
		card:     card,
	}
}
