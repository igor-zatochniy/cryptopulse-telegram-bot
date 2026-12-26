package telegram

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Callback-и розсилки: зведення раз на день або курс за інтервалом.
const (
	DigestPrefix        = "digest_"
	DigestMenuCallback  = "digest_menu"
	DigestHoursCallback = "digest_hours"
	DigestOftenCallback = "digest_often"
	DigestOnCallback    = "digest_on"
	DigestOffCallback   = "digest_off"
	DigestTimePrefix    = "digest_at_"
)

// DefaultDigestMinute — 09:00 за Києвом.
const DefaultDigestMinute = 9 * 60

// digestMinutes — найзручніші години на першому екрані; решту відкриває «Інший час».
var digestMinutes = []int{6 * 60, 7 * 60, 8 * 60, DefaultDigestMinute, 12 * 60, 18 * 60, 21 * 60, 0}

// AllowedDigestMinute перевіряє хвилину доби із callback.
func AllowedDigestMinute(minute int) bool { return minute >= 0 && minute < 24*60 }

// ParseDigestTime читає час із команди: 7, 07:30, 7.30 або 24:00.
func ParseDigestTime(text string) (int, bool) {
	hourText, minuteText, found := strings.Cut(strings.Replace(text, ".", ":", 1), ":")
	if !found {
		minuteText = "00"
	}
	hour, hourErr := strconv.ParseUint(hourText, 10, 8)
	minute, minuteErr := strconv.ParseUint(minuteText, 10, 8)
	if hourErr != nil || minuteErr != nil || len(minuteText) != 2 || minute > 59 || hour*60+minute > 24*60 {
		return 0, false
	}
	return int((hour*60 + minute) % (24 * 60)), true
}

// FormatDigestMinute показує хвилину доби як 09:00.
func FormatDigestMinute(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

var digestMessages = map[string]map[string]string{
	"ua": {
		"daily": "Зведення щодня о %s", "next_today": "Наступне прийде сьогодні.", "next_tomorrow": "Наступне прийде завтра.", "next_midnight": "Наступне прийде опівночі.",
		"hours": "Обери годину", "hours_note": "За київським часом. Точний час можна задати командою:\n`/time 07:30`",
		"bad_time": "Не зрозумів час", "bad_time_note": "Обери годину або напиши час так:\n`/time 07:30`",
		"daily_note": "Ціни, зміна за добу й найближчий рівень. Раз на день, без звуку, за київським часом.",
		"often":      "Курс кожні %s", "often_note": "Можна отримувати одне зведення на день: обери час.",
		"off": "Розсилку вимкнено", "off_note": "Цінові алерти працюють далі.",
		"btn_hours": "Інший час", "btn_often": "Частіше", "btn_off": "Вимкнути", "btn_on": "Увімкнути знову", "btn_time": "Змінити час", "btn_mine": "Мої алерти",
		"night": "Уночі", "day": "За добу",
		"reached": "%s %s дійшов до твого рівня %s", "reached_many": "%s спрацювали алерти: %s",
		"rose": "%s виріс на %s за добу", "fell": "%s впав на %s за добу", "flat": "%s за добу майже не змінився", "title": "Ціни на %s",
		"nearest":   "Найближчий рівень: %s, ще\u00a0%s.",
		"no_alerts": "Активних алертів немає. Постав рівень у «Мої алерти», і я напишу, коли ціна до нього дійде.",
		"footer":    "Раз на день, без звуку",
	},
	"en": {
		"daily": "Daily summary at %s", "next_today": "The next one comes today.", "next_tomorrow": "The next one comes tomorrow.", "next_midnight": "The next one comes at midnight.",
		"hours": "Pick an hour", "hours_note": "Kyiv time. To set the exact minute, send:\n`/time 07:30`",
		"bad_time": "I did not get the time", "bad_time_note": "Pick an hour or send the time like this:\n`/time 07:30`",
		"daily_note": "Prices, 24 hour change and your nearest level. Once a day, silent, Kyiv time.",
		"often":      "Prices every %s", "often_note": "You can get one summary a day instead: pick a time.",
		"off": "Scheduled messages are off", "off_note": "Price alerts keep working.",
		"btn_hours": "Other time", "btn_often": "More often", "btn_off": "Turn off", "btn_on": "Turn on again", "btn_time": "Change time", "btn_mine": "My alerts",
		"night": "Overnight", "day": "Over the past day",
		"reached": "%s %s reached your level %s", "reached_many": "%s these alerts fired: %s",
		"rose": "%s is up %s in 24 hours", "fell": "%s is down %s in 24 hours", "flat": "%s barely moved in 24 hours", "title": "Prices at %s",
		"nearest":   "Nearest level: %s, %s\u00a0left.",
		"no_alerts": "You have no active alerts. Set a level in “My alerts” and I will write when the price gets there.",
		"footer":    "Once a day, silent",
	},
	"ru": {
		"daily": "Сводка каждый день в %s", "next_today": "Следующая придёт сегодня.", "next_tomorrow": "Следующая придёт завтра.", "next_midnight": "Следующая придёт в полночь.",
		"hours": "Выбери час", "hours_note": "По киевскому времени. Точное время можно задать командой:\n`/time 07:30`",
		"bad_time": "Не понял время", "bad_time_note": "Выбери час или напиши время так:\n`/time 07:30`",
		"daily_note": "Цены, изменение за сутки и ближайший уровень. Раз в день, без звука, по киевскому времени.",
		"often":      "Курс каждые %s", "often_note": "Можно получать одну сводку в день: выбери время.",
		"off": "Рассылка выключена", "off_note": "Ценовые алерты работают дальше.",
		"btn_hours": "Другое время", "btn_often": "Чаще", "btn_off": "Выключить", "btn_on": "Включить снова", "btn_time": "Изменить время", "btn_mine": "Мои алерты",
		"night": "Ночью", "day": "За сутки",
		"reached": "%s %s дошёл до твоего уровня %s", "reached_many": "%s сработали алерты: %s",
		"rose": "%s вырос на %s за сутки", "fell": "%s упал на %s за сутки", "flat": "%s за сутки почти не изменился", "title": "Цены на %s",
		"nearest":   "Ближайший уровень: %s, ещё\u00a0%s.",
		"no_alerts": "Активных алертов нет. Поставь уровень в «Мои алерты», и я напишу, когда цена до него дойдёт.",
		"footer":    "Раз в день, без звука",
	},
}

// DigestText повертає текст розсилки або український fallback.
func DigestText(lang, key string) string {
	if text := digestMessages[lang][key]; text != "" {
		return text
	}
	return digestMessages["ua"][key]
}

var monthNames = map[string][12]string{
	"ua": {"січня", "лютого", "березня", "квітня", "травня", "червня", "липня", "серпня", "вересня", "жовтня", "листопада", "грудня"},
	"en": {"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	"ru": {"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"},
}

// FormatDay показує день і місяць: 26 грудня.
func FormatDay(lang string, day, month int) string {
	names, ok := monthNames[lang]
	if !ok {
		names = monthNames["ua"]
	}
	if lang == "en" {
		return names[month-1] + " " + strconv.Itoa(day)
	}
	return strconv.Itoa(day) + " " + names[month-1]
}

// FormatInterval показує інтервал розсилки: 15 хв або 6 год.
func FormatInterval(lang string, minutes int) string {
	if minutes >= 60 {
		return strconv.Itoa(minutes/60) + " " + Text(lang, "unit_h")
	}
	return strconv.Itoa(minutes) + " " + Text(lang, "unit_m")
}

func digestButton(lang, key, callback string) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(DigestText(lang, key), callback)
}

// ScheduleKeyboard — вибір часу зведення; current позначає вибраний, -1 — жодного.
func ScheduleKeyboard(lang string, current int) *tgbotapi.InlineKeyboardMarkup {
	rows := digestTimeRows(digestMinutes, 4, current, FormatDigestMinute)
	keyboard := tgbotapi.NewInlineKeyboardMarkup(append(rows,
		tgbotapi.NewInlineKeyboardRow(digestButton(lang, "btn_hours", DigestHoursCallback), digestButton(lang, "btn_often", DigestOftenCallback)),
		tgbotapi.NewInlineKeyboardRow(digestButton(lang, "btn_off", DigestOffCallback), settingsButton(lang)))...)
	return &keyboard
}

// HoursKeyboard — усі години доби: ніч, ранок, день і вечір окремими рядами.
func HoursKeyboard(lang string, current int) *tgbotapi.InlineKeyboardMarkup {
	minutes := make([]int, 24)
	for hour := range minutes {
		minutes[hour] = hour * 60
	}
	rows := digestTimeRows(minutes, 6, current, func(minute int) string { return fmt.Sprintf("%02d", minute/60) })
	keyboard := tgbotapi.NewInlineKeyboardMarkup(append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "back"), DigestMenuCallback)))...)
	return &keyboard
}

func digestTimeRows(minutes []int, perRow, current int, name func(int) string) [][]tgbotapi.InlineKeyboardButton {
	var rows [][]tgbotapi.InlineKeyboardButton
	for chunk := range slices.Chunk(minutes, perRow) {
		var row []tgbotapi.InlineKeyboardButton
		for _, minute := range chunk {
			label := name(minute)
			if minute == current {
				label = "• " + label
			}
			row = append(row, tgbotapi.NewInlineKeyboardButtonData(label, DigestTimePrefix+strconv.Itoa(minute)))
		}
		rows = append(rows, row)
	}
	return rows
}

// IntervalMenuKeyboard — інтервали з виходом до вибору часу.
func IntervalMenuKeyboard(lang string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := IntervalKeyboard(lang)
	keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "back"), DigestMenuCallback)))
	return &keyboard
}

// IntervalSetKeyboard — дії після вибору інтервалу.
func IntervalSetKeyboard(lang string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		digestButton(lang, "btn_time", DigestMenuCallback), digestButton(lang, "btn_off", DigestOffCallback)))
	return &keyboard
}

// DigestKeyboard — дії під зведенням.
func DigestKeyboard(lang string, alertsEnabled bool) *tgbotapi.InlineKeyboardMarkup {
	first := tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(Text(lang, "btn_upd"), "refresh_price"))
	if alertsEnabled {
		first = tgbotapi.NewInlineKeyboardRow(
			digestButton(lang, "btn_mine", AlertListCallback),
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_prices"), AlertHomeCallback))
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(first, tgbotapi.NewInlineKeyboardRow(
		digestButton(lang, "btn_time", DigestMenuCallback), digestButton(lang, "btn_off", DigestOffCallback)))
	return &keyboard
}

// DigestOffKeyboard дає повернути розсилку одним натисканням.
func DigestOffKeyboard(lang string, alertsEnabled bool) *tgbotapi.InlineKeyboardMarkup {
	row := tgbotapi.NewInlineKeyboardRow(digestButton(lang, "btn_on", DigestOnCallback))
	if alertsEnabled {
		row = append(row, digestButton(lang, "btn_mine", AlertListCallback))
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(row, tgbotapi.NewInlineKeyboardRow(settingsButton(lang)))
	return &keyboard
}
