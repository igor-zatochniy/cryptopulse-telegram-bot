package telegram

var commandDescriptions = map[string]map[string]string{
	"ua": {
		"new": "Новий алерт", "alerts": "Мої алерти", "price": "Курс зараз",
		"settings": "Налаштування, мова · Language", "help": "Що можна написати",
	},
	"en": {
		"new": "New alert", "alerts": "My alerts", "price": "Prices now",
		"settings": "Settings, language", "help": "What you can send",
	},
	"ru": {
		"new": "Новый алерт", "alerts": "Мои алерты", "price": "Курс сейчас",
		"settings": "Настройки, язык · Language", "help": "Что можно написать",
	},
}

// CommandDescription — опис команди в меню Telegram.
func CommandDescription(lang, command string) string {
	if text := commandDescriptions[lang][command]; text != "" {
		return text
	}
	return commandDescriptions["ua"][command]
}
