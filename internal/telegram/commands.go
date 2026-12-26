package telegram

var commandDescriptions = map[string]map[string]string{
	"ua": {
		"start": "Курс і алерт одним натисканням", "alerts": "Мої алерти", "price": "Курс зараз", "settings": "Налаштування",
		"invite": "Поклич друга: +5 місць", "subscribe": "Зведення раз на день", "unsubscribe": "Вимкнути розсилку",
		"interval": "Час або частота розсилки", "language": "Мова · Language", "help": "Що можна написати",
	},
	"en": {
		"start": "Price and a one-tap alert", "alerts": "My alerts", "price": "Prices now", "settings": "Settings",
		"invite": "Invite a friend: +5 slots", "subscribe": "Daily summary", "unsubscribe": "Turn scheduled messages off",
		"interval": "Time or frequency of messages", "language": "Language", "help": "What you can send",
	},
	"ru": {
		"start": "Курс и алерт одним нажатием", "alerts": "Мои алерты", "price": "Курс сейчас", "settings": "Настройки",
		"invite": "Позови друга: +5 мест", "subscribe": "Сводка раз в день", "unsubscribe": "Выключить рассылку",
		"interval": "Время или частота рассылки", "language": "Язык · Language", "help": "Что можно написать",
	},
}

// CommandDescription — опис команди в меню Telegram.
func CommandDescription(lang, command string) string {
	if text := commandDescriptions[lang][command]; text != "" {
		return text
	}
	return commandDescriptions["ua"][command]
}
