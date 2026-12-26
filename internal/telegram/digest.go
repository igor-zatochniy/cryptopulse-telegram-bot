package telegram

import (
	"fmt"
	"slices"
	"strconv"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Callback-и розсилки: зведення раз на день або курс за інтервалом.
const (
	DigestPrefix        = "digest_"
	DigestMenuCallback  = "digest_menu"
	DigestOftenCallback = "digest_often"
	DigestOnCallback    = "digest_on"
	DigestOffCallback   = "digest_off"
	DigestTimePrefix    = "digest_at_"
)

// DefaultDigestMinute — 09:00 за Києвом.
const DefaultDigestMinute = 9 * 60

// digestMinutes — години на кнопках. Усі вони після нічного переведення годинника, тому час доби завжди однозначний.
var digestMinutes = []int{7 * 60, 8 * 60, DefaultDigestMinute, 10 * 60, 12 * 60, 18 * 60, 21 * 60}

// AllowedDigestMinute перевіряє час із callback.
func AllowedDigestMinute(minute int) bool { return slices.Contains(digestMinutes, minute) }

// FormatDigestMinute показує хвилину доби як 09:00.
func FormatDigestMinute(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

var digestMessages = map[string]map[string]string{
	"ua": {
		"daily": "Зведення щодня о %s", "next_today": "Наступне прийде сьогодні.", "next_tomorrow": "Наступне прийде завтра.",
		"daily_note": "Ціни, зміна за добу й найближчий рівень. Раз на день, без звуку, за київським часом.",
		"often":      "Курс кожні %s", "often_note": "Можна отримувати одне зведення на день: обери час.",
		"off": "Розсилку вимкнено", "off_note": "Цінові алерти працюють далі.",
		"btn_often": "Частіше", "btn_off": "Вимкнути", "btn_on": "Увімкнути знову", "btn_time": "Змінити час", "btn_mine": "Мої алерти",
		"night": "Уночі", "day": "За добу",
		"reached": "%s %s дійшов до твого рівня %s", "reached_many": "%s спрацювали алерти: %s",
		"rose": "%s виріс на %s за добу", "fell": "%s впав на %s за добу", "flat": "%s за добу майже не змінився", "title": "Ціни на %s",
		"nearest":   "Найближчий рівень: %s, ще\u00a0%s.",
		"no_alerts": "Активних алертів немає. Постав рівень у «Мої алерти», і я напишу, коли ціна до нього дійде.",
		"footer":    "Раз на день, без звуку",
	},
	"en": {
		"daily": "Daily summary at %s", "next_today": "The next one comes today.", "next_tomorrow": "The next one comes tomorrow.",
		"daily_note": "Prices, 24 hour change and your nearest level. Once a day, silent, Kyiv time.",
		"often":      "Prices every %s", "often_note": "You can get one summary a day instead: pick a time.",
		"off": "Scheduled messages are off", "off_note": "Price alerts keep working.",
		"btn_often": "More often", "btn_off": "Turn off", "btn_on": "Turn on again", "btn_time": "Change time", "btn_mine": "My alerts",
		"night": "Overnight", "day": "Over the past day",
		"reached": "%s %s reached your level %s", "reached_many": "%s these alerts fired: %s",
		"rose": "%s is up %s in 24 hours", "fell": "%s is down %s in 24 hours", "flat": "%s barely moved in 24 hours", "title": "Prices at %s",
		"nearest":   "Nearest level: %s, %s\u00a0left.",
		"no_alerts": "You have no active alerts. Set a level in “My alerts” and I will write when the price gets there.",
		"footer":    "Once a day, silent",
	},
	"ru": {
		"daily": "Сводка каждый день в %s", "next_today": "Следующая придёт сегодня.", "next_tomorrow": "Следующая придёт завтра.",
		"daily_note": "Цены, изменение за сутки и ближайший уровень. Раз в день, без звука, по киевскому времени.",
		"often":      "Курс каждые %s", "often_note": "Можно получать одну сводку в день: выбери время.",
		"off": "Рассылка выключена", "off_note": "Ценовые алерты работают дальше.",
		"btn_often": "Чаще", "btn_off": "Выключить", "btn_on": "Включить снова", "btn_time": "Изменить время", "btn_mine": "Мои алерты",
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
	var rows [][]tgbotapi.InlineKeyboardButton
	const perRow = 4
	for start := 0; start < len(digestMinutes); start += perRow {
		var row []tgbotapi.InlineKeyboardButton
		for _, minute := range digestMinutes[start:min(start+perRow, len(digestMinutes))] {
			name := FormatDigestMinute(minute)
			if minute == current {
				name = "• " + name
			}
			row = append(row, tgbotapi.NewInlineKeyboardButtonData(name, DigestTimePrefix+strconv.Itoa(minute)))
		}
		rows = append(rows, row)
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		digestButton(lang, "btn_often", DigestOftenCallback), digestButton(lang, "btn_off", DigestOffCallback)))
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return &keyboard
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
	keyboard := tgbotapi.NewInlineKeyboardMarkup(row)
	return &keyboard
}
