package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// coinLevel — рівень монети, який попросили разом з іншими.
type coinLevel struct {
	symbol string
	target float64
}

func (l coinLevel) name(lang string) string {
	return coinLabel(l.symbol) + " " + apptelegram.FormatUSD(lang, l.target)
}

// severalRequestsScreen відповідає на повідомлення з кількома рівнями: «btc 55000, eth 1800».
func (a *App) severalRequestsScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang string, requests []apptelegram.AlertRequest) (screen, error) {
	var levels []coinLevel
	var notes []string
	for _, request := range requests {
		if request.Unknown {
			notes = append(notes, fmt.Sprintf(apptelegram.AlertText(lang, "other_coin"), request.Coin)+".")
			continue
		}
		symbol := request.Coin + "USDT"
		entry, ok := a.priceCache.Load(symbol)
		if !ok {
			return alertProblemScreen(lang, symbol, "stale"), nil
		}
		if request.Percent != 0 {
			target, err := alertTarget(entry.Current, request.Percent)
			if err != nil {
				notes = append(notes, fmt.Sprintf(apptelegram.AlertText(lang, "line_far"),
					request.Coin+" "+apptelegram.FormatAlertPercent(request.Percent)))
				continue
			}
			levels = append(levels, coinLevel{symbol, apptelegram.RoundPrice(target)})
			continue
		}
		if request.InUAH {
			rate, ok := a.uahRate(time.Now().UTC())
			if !ok {
				return screen{text: apptelegram.AlertText(lang, "no_uah"), keyboard: apptelegram.HelpKeyboard(lang)}, nil
			}
			for i := range request.Prices {
				request.Prices[i] /= rate
			}
		}
		_, target := a.requestedLevel(request)
		levels = append(levels, coinLevel{symbol, target})
	}
	return a.createSeveralAlertsScreen(ctx, db, updateID, chatID, lang, levels, notes)
}

// createSeveralAlertsScreen ставить кожен рівень окремо: один невдалий не заважає решті, про нього кажемо в notes.
func (a *App) createSeveralAlertsScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang string, levels []coinLevel, notes []string) (screen, error) {
	var created []priceAlert
	firstProblem, failed := "", coinLevel{}
	for _, level := range levels {
		entry, ok := a.priceCache.Load(level.symbol)
		var alerts []priceAlert
		problem := "stale"
		if ok {
			problem = "invalid"
			if ratio := level.target / entry.Current; ratio <= farLevelRatio && ratio >= 1.0/farLevelRatio {
				var err error
				alerts, problem, err = a.createPriceAlertsAtLevels(ctx, db, updateID, chatID, lang, level.symbol,
					[]alertLevel{{Target: level.target, Rising: level.target > entry.Current}}, 0)
				if err != nil {
					return screen{}, err
				}
			}
		}
		if problem == "" {
			created = append(created, alerts...)
			continue
		}
		if firstProblem == "" {
			firstProblem, failed = problem, level
		}
		notes = append(notes, fmt.Sprintf(apptelegram.AlertText(lang, levelProblemLine(problem)), level.name(lang)))
	}

	switch {
	case len(created) == 0 && firstProblem != "":
		entry, _ := a.priceCache.Load(failed.symbol)
		return a.levelProblemScreen(ctx, db, chatID, lang, failed.symbol, firstProblem,
			[]alertLevel{{Target: failed.target, Rising: failed.target > entry.Current}}, 0)
	case len(created) == 0:
		return screen{text: strings.Join(notes, "\n"), keyboard: apptelegram.AlertCoinsKeyboard(lang)}, nil
	case len(created) == 1 && len(notes) == 0, len(created) == 2 && len(notes) == 0 &&
		created[0].Symbol == created[1].Symbol && (created[0].Percent > 0) != (created[1].Percent > 0):
		return a.confirmAlerts(ctx, db, chatID, lang, created[0].Symbol, created, 0)
	}
	return a.severalAlertsScreen(lang, created, notes), nil
}

func levelProblemLine(problem string) string {
	switch problem {
	case "invalid":
		return "line_far"
	case "limit":
		return "line_full"
	default:
		return "line_failed"
	}
}

// severalAlertsScreen підтверджує одразу кілька рівнів, зокрема різних монет.
func (a *App) severalAlertsScreen(lang string, created []priceAlert, notes []string) screen {
	var ids []int64
	lines := make([]string, len(created))
	card := cards.Card{Kind: cards.Mine, Lang: lang, Time: time.Now().In(a.kyivLoc).Format("15:04") + ", " + apptelegram.Text(lang, "city")}
	for i, alert := range created {
		if !alert.Kept {
			ids = append(ids, alert.ID)
		}
		lines[i] = coinLabel(alert.Symbol) + " " + apptelegram.AlertLevelName(lang, alert.Percent > 0, alert.Target)
		card.Alerts = append(card.Alerts, cards.Alert{Coin: coinLabel(alert.Symbol), Price: alert.Base, Base: alert.Base, Target: alert.Target})
	}
	if rate, ok := a.uahRate(time.Now().UTC()); ok {
		card.UAHRate = rate
	}
	heading := "done"
	if len(ids) == 0 {
		heading = "already"
	}
	title := "*" + apptelegram.AlertText(lang, heading) + "*\n\n" + apptelegram.AlertText(lang, "watch_many")
	extra := ""
	if len(notes) > 0 {
		extra = "\n\n" + strings.Join(notes, "\n")
	}
	return screen{
		text:     title + "\n\n" + strings.Join(lines, "\n") + extra,
		keyboard: apptelegram.AlertCreatedKeyboard(lang, coinLabel(created[0].Symbol), ids, 0, 0, false),
		card:     a.newCard(card, title+extra),
	}
}

// addNote вставляє рядок одразу після заголовка, однаково в текст і в підпис під карткою.
func (s *screen) addNote(note string) {
	insert := func(text string) string { return strings.Replace(text, "\n\n", "\n\n"+note+"\n", 1) }
	s.text = insert(s.text)
	if s.card != nil && s.card.Caption != "" {
		s.card.Caption = insert(s.card.Caption)
	}
}

// followAllScreen ставить той самий крок від ціни зараз на всі монети з кнопки під спільним сповіщенням.
func (a *App) followAllScreen(ctx context.Context, db databaseExecutor, updateID, chatID int64, lang string, percent float64, coins []string) (screen, error) {
	requests := make([]apptelegram.AlertRequest, len(coins))
	for i, coin := range coins {
		requests[i] = apptelegram.AlertRequest{Coin: coin, Percent: percent}
	}
	return a.severalRequestsScreen(ctx, db, updateID, chatID, lang, requests)
}

// stopScreen — відповідь на «стоп»: вимикає розсилку, а якщо її немає, показує алерти, які можна прибрати.
func (a *App) stopScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string) (screen, error) {
	subscribed, err := a.isSubscribedWithDB(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	if subscribed {
		return a.subscriptionOffScreen(lang), a.unsubscribe(ctx, db, chatID)
	}
	alerts, err := a.listPriceAlerts(ctx, db, chatID, 0)
	if err != nil {
		return screen{}, err
	}
	if len(alerts) > 0 {
		return a.myAlertsScreen(ctx, db, chatID, lang, 0, "stop_alerts")
	}
	return screen{
		text:     "*" + apptelegram.AlertText(lang, "silent") + "*\n" + apptelegram.AlertText(lang, "silent_note"),
		keyboard: apptelegram.HelpKeyboard(lang),
	}, nil
}
