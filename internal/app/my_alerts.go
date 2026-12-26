package app

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	// maxPicturedAlerts — довший список Telegram зменшив би до нечитабельного; решта є на кнопках.
	maxPicturedAlerts = 12
	fewPlacesLeft     = 3
)

// myAlert — алерт разом із поточною ціною монети.
type myAlert struct {
	priceAlert
	name  string
	price PriceEntry
	fresh bool
}

func (m myAlert) removed() bool { return m.Status == "canceled" }
func (m myAlert) fired() bool   { return m.Status == "triggered" }

// left — скільки відсотків лишилося до рівня. Без свіжої ціни алерт стоїть у кінці списку.
func (m myAlert) left() float64 {
	switch {
	case m.fired():
		return 0
	case !m.fresh:
		return math.Inf(1)
	}
	return math.Abs(m.Target/m.price.Current-1) * 100
}

// loadMyAlerts повертає алерти чату від найближчого до рівня.
func (a *App) loadMyAlerts(ctx context.Context, db databaseExecutor, chatID, removedID int64, lang string, now time.Time) ([]myAlert, error) {
	stored, err := a.listPriceAlerts(ctx, db, chatID, removedID)
	if err != nil {
		return nil, err
	}
	perCoin := make(map[string]int)
	for _, alert := range stored {
		perCoin[alert.Symbol]++
	}
	alerts := make([]myAlert, len(stored))
	for i, alert := range stored {
		mine := myAlert{priceAlert: alert, name: coinLabel(alert.Symbol)}
		if perCoin[alert.Symbol] > 1 {
			mine.name += " " + apptelegram.FormatUSD(lang, alert.Target)
		}
		entry, ok := a.priceCache.Load(alert.Symbol)
		mine.price, mine.fresh = entry, ok && !entry.UpdatedAt.IsZero() && priceAge(now, entry.UpdatedAt) <= priceFreshnessLimit
		alerts[i] = mine
	}
	sort.SliceStable(alerts, func(i, j int) bool { return alerts[i].left() < alerts[j].left() })
	return alerts, nil
}

// myAlertsScreen — екран «Мої алерти». notice пояснює, що сталося після натискання; порожній показує найближчий рівень.
// focusID — алерт, якого стосується notice: щойно прибраний лишається на екрані, доки його можна повернути.
func (a *App) myAlertsScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string, focusID int64, notice string) (screen, error) {
	now := time.Now().UTC()
	alerts, err := a.loadMyAlerts(ctx, db, chatID, focusID, lang, now)
	if err != nil {
		return screen{}, err
	}
	return a.renderMyAlerts(ctx, db, chatID, lang, alerts, focusID, notice, now)
}

func (a *App) renderMyAlerts(ctx context.Context, db databaseExecutor, chatID int64, lang string, alerts []myAlert, focusID int64, notice string, now time.Time) (screen, error) {
	if len(alerts) == 0 {
		return a.noAlertsScreen(chatID, lang, notice, now), nil
	}
	stats, err := loadInviteStats(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}

	heading := myAlertsHeading(lang, alerts, focusID, notice)
	active := 0
	lines := make([]string, len(alerts))
	buttons := make([]apptelegram.MyAlert, len(alerts))
	var oldest time.Time
	for i, alert := range alerts {
		if !alert.removed() {
			active++
		}
		if i == 0 || alert.price.UpdatedAt.Before(oldest) {
			oldest = alert.price.UpdatedAt
		}
		lines[i] = alert.line(lang)
		buttons[i] = apptelegram.MyAlert{ID: alert.ID, Name: alert.name, Removed: alert.removed()}
	}
	title := "*" + heading + "*\n" + fmt.Sprintf(apptelegram.AlertText(lang, "mine_count"),
		strconv.Itoa(active), strconv.Itoa(stats.places()))
	text := append([]string{title, ""}, lines...)
	text = append(append(text, ""), a.priceTimeLines(lang, oldest, now)...)
	caption := title
	if len(alerts) > maxPicturedAlerts {
		caption += "\n" + fmt.Sprintf(apptelegram.AlertText(lang, "mine_pictured"), maxPicturedAlerts)
	}
	// Запрошення доречне, коли місця закінчуються; решту часу воно є в налаштуваннях.
	canInvite := a.priceAlertsEnabled && chatID > 0 && stats.places() < maxPlaces && stats.places()-active <= fewPlacesLeft
	return screen{
		text:       strings.Join(text, "\n"),
		keyboard:   apptelegram.MyAlertsKeyboard(lang, buttons, a.priceAlertsEnabled, canInvite),
		card:       a.myAlertsCard(lang, alerts[:min(len(alerts), maxPicturedAlerts)], caption, now),
		ownMessage: true,
	}, nil
}

// line — алерт одним рядком: SOL ▲ $188.23 · ще 213.6%.
func (m myAlert) line(lang string) string {
	line := coinLabel(m.Symbol) + " " + apptelegram.AlertLevelName(lang, m.Percent > 0, m.Target)
	if status := m.statusText(lang); status != "" {
		line += " · " + status
	}
	return line
}

func (m myAlert) statusText(lang string) string {
	switch {
	case m.removed():
		return apptelegram.AlertText(lang, "mine_gone")
	case m.fired():
		return apptelegram.AlertText(lang, "mine_fired")
	case !m.fresh:
		return ""
	}
	return fmt.Sprintf(apptelegram.AlertText(lang, "mine_left"), apptelegram.FormatDistance(m.left()))
}

func myAlertsHeading(lang string, alerts []myAlert, focusID int64, notice string) string {
	switch notice {
	case "":
	case "mine_removed", "mine_restored":
		for _, alert := range alerts {
			if alert.ID == focusID {
				return fmt.Sprintf(apptelegram.AlertText(lang, notice), alert.name)
			}
		}
		return apptelegram.AlertText(lang, "mine")
	default:
		return apptelegram.AlertText(lang, notice)
	}

	var watched []myAlert
	for _, alert := range alerts {
		if !alert.removed() && !alert.fired() {
			watched = append(watched, alert)
		}
	}
	switch {
	case len(watched) == 0 || !watched[0].fresh:
		return apptelegram.AlertText(lang, "mine")
	case len(watched) == 1:
		return fmt.Sprintf(apptelegram.AlertText(lang, "mine_only"), watched[0].name, apptelegram.FormatDistance(watched[0].left()))
	default:
		return fmt.Sprintf(apptelegram.AlertText(lang, "mine_nearest"), watched[0].name)
	}
}

// noAlertsScreen замість порожнього списку одразу пропонує поставити алерт.
func (a *App) noAlertsScreen(chatID int64, lang, notice string, now time.Time) screen {
	if notice == "" || !a.priceAlertsEnabled {
		notice = "empty"
	}
	heading := "*" + apptelegram.AlertText(lang, notice) + "*\n\n"
	reply := a.startScreen(chatID, lang, now)
	reply.text = heading + reply.text
	if reply.card != nil {
		reply.card.Caption = heading + reply.card.Caption
	}
	return reply
}

// myAlertsCard не малює відстань, якщо хоча б одна ціна застаріла: тоді екран лишається текстовим.
func (a *App) myAlertsCard(lang string, alerts []myAlert, caption string, now time.Time) *messageCard {
	card := cards.Card{Kind: cards.Mine, Lang: lang, Time: now.In(a.kyivLoc).Format("15:04") + ", " + apptelegram.Text(lang, "city")}
	for _, alert := range alerts {
		if !alert.fresh {
			return nil
		}
		row := cards.Alert{Coin: coinLabel(alert.Symbol), Price: alert.price.Current, Base: alert.Base, Target: alert.Target}
		switch {
		case alert.removed():
			row.State = cards.Removed
		case alert.fired():
			row.State = cards.Fired
		}
		card.Alerts = append(card.Alerts, row)
	}
	if rate, ok := a.uahRate(now); ok {
		card.UAHRate = rate
	}
	return a.newCard(card, caption)
}

func (a *App) removePriceAlertScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, rawID string) (screen, error) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return a.myAlertsScreen(ctx, db, chatID, lang, 0, "not_found")
	}
	canceled, err := a.cancelPriceAlert(ctx, db, chatID, id)
	if err != nil {
		return screen{}, err
	}
	now := time.Now().UTC()
	alerts, err := a.loadMyAlerts(ctx, db, chatID, id, lang, now)
	if err != nil {
		return screen{}, err
	}
	notice := "not_found"
	if canceled {
		notice = "canceled"
	}
	// Повторне натискання бачить уже скасований алерт і показує той самий екран. Алерт, який уже спрацював, не повертаємо.
	for _, alert := range alerts {
		if alert.ID == id {
			notice = "mine_removed"
		}
	}
	return a.renderMyAlerts(ctx, db, chatID, lang, alerts, id, notice, now)
}

func (a *App) restorePriceAlertScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, rawID string) (screen, error) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return a.myAlertsScreen(ctx, db, chatID, lang, 0, "not_found")
	}
	alert, problem, err := a.restorePriceAlert(ctx, db, chatID, id)
	if err != nil {
		return screen{}, err
	}
	switch problem {
	case "":
		return a.myAlertsScreen(ctx, db, chatID, lang, id, "mine_restored")
	case "passed":
		return a.passedLevelScreen(chatID, lang, alert.Symbol, alert.Target), nil
	default:
		// Прибраний алерт лишається на екрані, щоб повернення можна було повторити.
		return a.myAlertsScreen(ctx, db, chatID, lang, id, problem)
	}
}
