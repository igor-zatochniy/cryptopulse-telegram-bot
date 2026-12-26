package telegram

import (
	"fmt"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Callback-и налаштувань містять нове значення, тому повторне натискання нічого не псує.
const (
	SettingsPrefix           = "settings_"
	SettingsCallback         = "settings_menu"
	SettingsQuietOnCallback  = "settings_quiet_on"
	SettingsQuietOffCallback = "settings_quiet_off"
	SettingsLanguagePrefix   = "settings_lang_"
)

var settingsMessages = map[string]map[string]string{
	"ua": {
		"title": "Налаштування", "note": "Натисни рядок, щоб змінити. Зберігається одразу.\nНіч триває з 23:00 до 07:00 за Києвом.",
		"digest": "Зведення: %s", "digest_daily": "щодня о %s", "digest_often": "кожні %s", "digest_off": "вимкнено",
		"night": "Уночі: %s", "night_loud": "зі звуком", "night_quiet": "без звуку", "language": "Мова: українська",
	},
	"en": {
		"title": "Settings", "note": "Tap a line to change it. It is saved at once.\nNight is from 23:00 to 07:00 Kyiv time.",
		"digest": "Summary: %s", "digest_daily": "daily at %s", "digest_often": "every %s", "digest_off": "off",
		"night": "At night: %s", "night_loud": "with sound", "night_quiet": "silent", "language": "Language: English",
	},
	"ru": {
		"title": "Настройки", "note": "Нажми строку, чтобы изменить. Сохраняется сразу.\nНочь длится с 23:00 до 07:00 по Киеву.",
		"digest": "Сводка: %s", "digest_daily": "каждый день в %s", "digest_often": "каждые %s", "digest_off": "выключена",
		"night": "Ночью: %s", "night_loud": "со звуком", "night_quiet": "без звука", "language": "Язык: русский",
	},
}

// SettingsText повертає текст налаштувань або український fallback.
func SettingsText(lang, key string) string {
	if text := settingsMessages[lang][key]; text != "" {
		return text
	}
	return settingsMessages["ua"][key]
}

// nextLanguage перемикає мови по колу.
func nextLanguage(lang string) string {
	switch lang {
	case "en":
		return "ru"
	case "ru":
		return "ua"
	default:
		return "en"
	}
}

// SettingsKeyboard — рядок на кожне налаштування з поточним значенням.
func SettingsKeyboard(lang, digest string, quietNights, alertsEnabled, canInvite bool) *tgbotapi.InlineKeyboardMarkup {
	night, nightCallback := "night_loud", SettingsQuietOnCallback
	if quietNights {
		night, nightCallback = "night_quiet", SettingsQuietOffCallback
	}
	rows := [][]tgbotapi.InlineKeyboardButton{
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf(SettingsText(lang, "digest"), digest), DigestMenuCallback)),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf(SettingsText(lang, "night"), SettingsText(lang, night)), nightCallback)),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(SettingsText(lang, "language"), SettingsLanguagePrefix+nextLanguage(lang))),
	}
	if alertsEnabled {
		row := tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(DigestText(lang, "btn_mine"), AlertListCallback))
		if canInvite {
			row = append(row, inviteButton(lang))
		}
		rows = append(rows, row)
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return &keyboard
}

func settingsButton(lang string) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(SettingsText(lang, "title"), SettingsCallback)
}
