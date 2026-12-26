package telegram

import (
	"slices"
	"strconv"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// StatsPrefix — періоди звіту про джерела: stats_30 — за 30 днів, stats_0 — за весь час.
const StatsPrefix = "stats_"

var statsDays = []int{7, 30, 0}

// AllowedStatsDays перевіряє період із callback.
func AllowedStatsDays(days int) bool { return slices.Contains(statsDays, days) }

var statsMessages = map[string]map[string]string{
	"ua": {
		"title": "Звідки приходять люди", "summary": "Відкрили бота: %d. Поставили алерт: %d (%s).",
		"source": "мітка", "opened": "старт", "alerted": "алерт", "using": "зараз", "direct": "без мітки", "friend": "друзі", "rest": "решта",
		"legend": "«Зараз» — у кого працює алерт або розсилка.", "nobody": "За цей час нових людей не було.",
		"before": "Прийшли до початку обліку: %d.", "link": "Посилання для реклами:",
		"link_note": "Замість ads1 постав будь-яку назву латиницею: вона з'явиться у звіті.",
		"days_7":    "7 днів", "days_30": "30 днів", "days_0": "Увесь час",
	},
	"en": {
		"title": "Where people come from", "summary": "Opened the bot: %d. Set an alert: %d (%s).",
		"source": "label", "opened": "start", "alerted": "alert", "using": "now", "direct": "no label", "friend": "friends", "rest": "others",
		"legend": "“Now” means an alert or a scheduled message is on.", "nobody": "No new people in this period.",
		"before": "Came before tracking started: %d.", "link": "Link for ads:",
		"link_note": "Replace ads1 with any name in Latin letters: it will show up here.",
		"days_7":    "7 days", "days_30": "30 days", "days_0": "All time",
	},
	"ru": {
		"title": "Откуда приходят люди", "summary": "Открыли бота: %d. Поставили алерт: %d (%s).",
		"source": "метка", "opened": "старт", "alerted": "алерт", "using": "сейчас", "direct": "без метки", "friend": "друзья", "rest": "остальные",
		"legend": "«Сейчас» — у кого работает алерт или рассылка.", "nobody": "За это время новых людей не было.",
		"before": "Пришли до начала учёта: %d.", "link": "Ссылка для рекламы:",
		"link_note": "Вместо ads1 поставь любое название латиницей: оно появится в отчёте.",
		"days_7":    "7 дней", "days_30": "30 дней", "days_0": "Всё время",
	},
}

// StatsText повертає текст звіту або український fallback.
func StatsText(lang, key string) string {
	if text := statsMessages[lang][key]; text != "" {
		return text
	}
	return statsMessages["ua"][key]
}

// StatsKeyboard перемикає період звіту.
func StatsKeyboard(lang string, current int) *tgbotapi.InlineKeyboardMarkup {
	var row []tgbotapi.InlineKeyboardButton
	for _, days := range statsDays {
		label := StatsText(lang, "days_"+strconv.Itoa(days))
		if days == current {
			label = "• " + label
		}
		row = append(row, tgbotapi.NewInlineKeyboardButtonData(label, StatsPrefix+strconv.Itoa(days)))
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(row)
	return &keyboard
}
