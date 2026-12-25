// Package telegram містить Telegram UI, локалізацію та класифікацію API-помилок.
package telegram

import (
	"errors"
	"net/http"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

var allowedLanguages = map[string]bool{
	"ua": true,
	"en": true,
	"ru": true,
}

var messages = map[string]map[string]string{
	"ua": {
		"start_now":       "%s зараз %s",
		"start_day":       "%s за добу",
		"start_ask":       "Написати, коли %s зрушить на %s?",
		"start_poll":      "Перевіряю ціни кожні 15 секунд.",
		"start_more":      "Курс за розкладом: /subscribe\nМова · Language: /language",
		"start_wait":      "Збираю свіжі ціни. Натисни «Оновити» за кілька секунд.",
		"subscribe":       "✅ Підписка активована! Змінити частоту: /interval",
		"subscribe_first": "⚠️ Спершу увімкни підписку: /subscribe",
		"unsubscribe":     "❌ Розсилку вимкнено. Налаштування мови збережено.",
		"price_hdr":       "💰 *Курси криптовалют:*",
		"interval_m":      "⚙️ *Обери частоту повідомлень:*",
		"interval_set":    "✅ Тепер я буду надсилати курс кожні %d %s.",
		"lang_sel":        "🌍 *Обери мову:*",
		"lang_fixed":      "✅ Мову змінено на Українську!",
		"price_data_time": "🕒 _Дані станом на %s (Київ)_",
		"stale_data":      "⚠️ Частина даних застаріла: останнє успішне оновлення було понад 1 хв тому.",
		"alert_hdr":       "🕒 *Планове оновлення (%s)*",
		"dynamics":        "Зміна за 24 години",
		"delay_warning":   "⚠️ Доставку затримано; знімок цін може бути застарілим.",
		"unit_m":          "хв",
		"unit_h":          "год",
		"btn_upd":         "🔄 Оновити",
		"db_err":          "❌ Виникла технічна помилка при збереженні даних. Спробуй трохи пізніше.",
		"no_data":         "немає даних",
		"city":            "Київ",
		"nbu_rate":        "курс НБУ",
	},
	"en": {
		"start_now":       "%s is at %s now",
		"start_day":       "%s in 24 hours",
		"start_ask":       "Want a message when %s moves by %s?",
		"start_poll":      "I check prices every 15 seconds.",
		"start_more":      "Scheduled rates: /subscribe\nLanguage: /language",
		"start_wait":      "Collecting fresh prices. Tap Update in a few seconds.",
		"subscribe":       "✅ Subscription activated! Change frequency: /interval",
		"subscribe_first": "⚠️ Please subscribe first: /subscribe",
		"unsubscribe":     "❌ You have unsubscribed. Language settings saved.",
		"price_hdr":       "💰 *Cryptocurrency rates:*",
		"interval_m":      "⚙️ *Choose alert frequency:*",
		"interval_set":    "✅ Now I will send the rates every %d %s.",
		"lang_sel":        "🌍 *Select your language:*",
		"lang_fixed":      "✅ Language changed to English!",
		"price_data_time": "🕒 _Data as of %s (Kyiv)_",
		"stale_data":      "⚠️ Some data is stale: the last successful update was more than 1 minute ago.",
		"alert_hdr":       "🕒 *Scheduled update (%s)*",
		"dynamics":        "Change over 24 hours",
		"delay_warning":   "⚠️ Delivery was delayed; this price snapshot may be stale.",
		"unit_m":          "min",
		"unit_h":          "h",
		"btn_upd":         "🔄 Update",
		"db_err":          "❌ A technical error occurred while saving data. Please try again later.",
		"no_data":         "no data available",
		"city":            "Kyiv",
		"nbu_rate":        "NBU rate",
	},
	"ru": {
		"start_now":       "%s сейчас %s",
		"start_day":       "%s за сутки",
		"start_ask":       "Написать, когда %s сдвинется на %s?",
		"start_poll":      "Проверяю цены каждые 15 секунд.",
		"start_more":      "Курс по расписанию: /subscribe\nЯзык · Language: /language",
		"start_wait":      "Собираю свежие цены. Нажми «Обновить» через несколько секунд.",
		"subscribe":       "✅ Подписка активирована! Изменить частоту: /interval",
		"subscribe_first": "⚠️ Сначала включи подписку: /subscribe",
		"unsubscribe":     "❌ Рассылка выключена. Настройки языка сохранены.",
		"price_hdr":       "💰 *Курсы криптовалют:*",
		"interval_m":      "⚙️ *Выбери частоту уведомлений:*",
		"interval_set":    "✅ Теперь я буду присылать курс каждые %d %s.",
		"lang_sel":        "🌍 *Выбери язык:*",
		"lang_fixed":      "✅ Язык изменен на Русский!",
		"price_data_time": "🕒 _Данные на %s (Киев)_",
		"stale_data":      "⚠️ Часть данных устарела: последнее успешное обновление было более 1 минуты назад.",
		"alert_hdr":       "🕒 *Плановое обновление (%s)*",
		"dynamics":        "Изменение за 24 часа",
		"delay_warning":   "⚠️ Доставка задержалась; снимок цен может быть устаревшим.",
		"unit_m":          "мин",
		"unit_h":          "ч",
		"btn_upd":         "🔄 Обновить",
		"db_err":          "❌ Произошла техническая ошибка при сохранении данных. Попробуй чуть позже.",
		"no_data":         "нет данных",
		"city":            "Киев",
		"nbu_rate":        "курс НБУ",
	},
}

// AllowedLanguage перевіряє підтримуваний language code.
func AllowedLanguage(language string) bool {
	return allowedLanguages[language]
}

// Text повертає переклад або український fallback.
func Text(language, key string) string {
	if languageMessages, ok := messages[language]; ok {
		if text, exists := languageMessages[key]; exists && text != "" {
			return text
		}
	}
	if text, exists := messages["ua"][key]; exists && text != "" {
		return text
	}
	return "⚠️ [Missing Translation]"
}

// RefreshKeyboard створює кнопку ручного оновлення курсу.
func RefreshKeyboard(language string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(Text(language, "btn_upd"), "refresh_price"),
		),
	)
	return &keyboard
}

// IntervalKeyboard створює клавіатуру доступних інтервалів сповіщень.
func IntervalKeyboard(language string) tgbotapi.InlineKeyboardMarkup {
	minutes := Text(language, "unit_m")
	hours := Text(language, "unit_h")
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("1 "+minutes, "int_1"),
			tgbotapi.NewInlineKeyboardButtonData("5 "+minutes, "int_5"),
			tgbotapi.NewInlineKeyboardButtonData("10 "+minutes, "int_10"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("15 "+minutes, "int_15"),
			tgbotapi.NewInlineKeyboardButtonData("30 "+minutes, "int_30"),
			tgbotapi.NewInlineKeyboardButtonData("1 "+hours, "int_60"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("3 "+hours, "int_180"),
			tgbotapi.NewInlineKeyboardButtonData("6 "+hours, "int_360"),
			tgbotapi.NewInlineKeyboardButtonData("12 "+hours, "int_720"),
			tgbotapi.NewInlineKeyboardButtonData("24 "+hours, "int_1440"),
		),
	)
}

// LanguageKeyboard створює клавіатуру підтримуваних мов.
func LanguageKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🇺🇦 UA", "setlang_ua"),
			tgbotapi.NewInlineKeyboardButtonData("🇺🇸 EN", "setlang_en"),
			tgbotapi.NewInlineKeyboardButtonData("🇷🇺 RU", "setlang_ru"),
		),
	)
}

// IsRejectedRequest визначає відмову Telegram, яку повтор того самого запиту не виправить:
// наприклад, повідомлення для редагування вже видалено.
func IsRejectedRequest(err error) bool {
	var telegramError *tgbotapi.Error
	return errors.As(err, &telegramError) && telegramError.Code == http.StatusBadRequest
}

// IsPermanentSendError визначає помилки, після яких Telegram chat більше недоступний.
func IsPermanentSendError(err error) bool {
	var telegramError *tgbotapi.Error
	if errors.As(err, &telegramError) {
		message := strings.ToLower(telegramError.Message)
		if telegramError.Code == http.StatusForbidden {
			return true
		}
		if telegramError.Code == http.StatusBadRequest {
			return strings.Contains(message, "chat not found") ||
				strings.Contains(message, "user is deactivated")
		}
		return false
	}

	message := strings.ToLower(err.Error())
	return strings.Contains(message, "chat not found") ||
		strings.Contains(message, "bot was blocked") ||
		strings.Contains(message, "user is deactivated") ||
		strings.Contains(message, "bot can't initiate conversation")
}
