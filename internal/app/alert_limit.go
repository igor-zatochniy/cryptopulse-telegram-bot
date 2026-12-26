package app

import (
	"context"
	"fmt"
	"time"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	limitSwapOptions = 3
	// telegramCallbackLimit — найбільша довжина callback data в Telegram, байтів.
	telegramCallbackLimit = 64
)

// limitScreen замість відмови пропонує вихід: замінити один із найдальших алертів або отримати нові місця.
func (a *App) limitScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, symbol string, levels []alertLevel, pair float64) (screen, error) {
	stats, err := loadInviteStats(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	alerts, err := a.loadMyAlerts(ctx, db, chatID, 0, lang, time.Now().UTC())
	if err != nil {
		return screen{}, err
	}
	note := apptelegram.AlertText(lang, "full_more")
	var options []apptelegram.SwapOption
	if len(levels) == 1 {
		wanted := levels[0]
		note = fmt.Sprintf(apptelegram.AlertText(lang, "full_swap"), coinLabel(symbol)+" "+apptelegram.AlertLevelName(lang, wanted.Rising, wanted.Target))
		for i := len(alerts) - 1; i >= 0 && len(options) < limitSwapOptions; i-- {
			alert := alerts[i]
			callback := apptelegram.AlertSwapCallback(alert.ID, coinLabel(symbol), wanted.Target, pair)
			if alert.fired() || len(callback) > telegramCallbackLimit {
				continue
			}
			options = append(options, apptelegram.SwapOption{Label: alert.line(lang), Callback: callback})
		}
	}
	gift := giftPlaces
	if chatID < 0 || stats.places() == maxPlaces {
		gift = 0
	}
	return screen{
		text:     "*" + fmt.Sprintf(apptelegram.AlertText(lang, "full"), stats.places()) + "*\n" + note,
		keyboard: apptelegram.LimitKeyboard(lang, options, gift),
	}, nil
}
