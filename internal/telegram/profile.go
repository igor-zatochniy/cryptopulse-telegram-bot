package telegram

// Profile — тексти профілю бота. Description видно в порожньому чаті до першого /start,
// About — у профілі та під посиланням, коли ботом діляться.
type Profile struct {
	About, Description string
}

var profiles = map[string]Profile{
	"ua": {
		About: "Напишу, коли BTC, ETH, SOL чи BNB дійде до твоєї ціни. У $ і ₴, безкоштовно. Розробник: @zatochniy",
		Description: "Обери монету й рівень ціни. Коли ціна до нього дійде, я напишу, навіть о третій ночі.\n\n" +
			"BTC, ETH, SOL і BNB у доларах та гривні. Перевіряю кожні 15 секунд.\n\n" +
			"Безкоштовно, до 10 алертів одночасно. Без реєстрації, гаманець і ключі не потрібні.",
	},
	"en": {
		About: "I'll message you when BTC, ETH, SOL or BNB hits your price. In $ and ₴, free. Made by @zatochniy",
		Description: "Pick a coin and a price level. When the price gets there, I'll message you, even at 3 a.m.\n\n" +
			"BTC, ETH, SOL and BNB in dollars and hryvnias. Checked every 15 seconds.\n\n" +
			"Free, up to 10 alerts at a time. No sign-up, no wallet or keys needed.",
	},
	"ru": {
		About: "Напишу, когда BTC, ETH, SOL или BNB дойдёт до твоей цены. В $ и ₴, бесплатно. Разработчик: @zatochniy",
		Description: "Выбери монету и уровень цены. Когда цена до него дойдёт, я напишу, даже в три часа ночи.\n\n" +
			"BTC, ETH, SOL и BNB в долларах и гривне. Проверяю каждые 15 секунд.\n\n" +
			"Бесплатно, до 10 алертов одновременно. Без регистрации, кошелёк и ключи не нужны.",
	},
}

// BotProfile повертає тексти профілю мовою lang.
func BotProfile(lang string) Profile { return profiles[lang] }
