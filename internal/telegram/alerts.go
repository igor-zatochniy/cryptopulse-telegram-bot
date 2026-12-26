package telegram

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// AlertCoins — монети, для яких доступні цінові алерти.
var AlertCoins = []string{"BTC", "ETH", "SOL", "BNB"}

const (
	AlertHomeCallback = "alerts_home"
	AlertListCallback = "alerts_list"
	AlertCoinPrefix   = "alerts_coin_"
	AlertSetPrefix    = "alerts_set_"
	AlertBothPrefix   = "alerts_both_"
	AlertUndoPrefix   = "alerts_undo_"
	AlertDeletePrefix = "alerts_del_"
	// AlertRestorePrefix повертає алерт, щойно прибраний кнопкою AlertDeletePrefix.
	AlertRestorePrefix = "alerts_back_"
	// AlertSwapPrefix прибирає один алерт і ставить замість нього новий.
	AlertSwapPrefix = "alerts_swap_"

	// Ці кнопки є лише в повідомленнях, надісланих попередніми версіями бота.
	AlertMenuCallback     = "alerts_menu"
	AlertAddPercentPrefix = "alerts_add_"
)

var callbackPricePattern = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,4})?$`)

var alertMessages = map[string]map[string]string{
	"ua": {
		"menu":        "За яким рівнем стежити?",
		"menu_now":    "%s зараз %s",
		"menu_custom": "Свій рівень: `/alerts %s +7.5`", "menu_text": "Або напиши свій рівень: `%s %s` чи `%s +7.5%%`",

		"btn_up": "Коли виросте до %s", "btn_down": "Коли впаде до %s",
		"btn_both": "Про обидва", "btn_other": "Інша монета", "btn_also": "Напиши й про %s",
		"btn_next": "Далі %s", "btn_pullback": "Відкат %s", "btn_rebound": "Відскок %s",
		"btn_cancel": "Скасувати", "btn_cancel_both": "Скасувати обидва", "btn_pick": "Обрати рівень",
		"list": "Усі алерти", "back": "Назад", "btn_new": "Новий алерт", "btn_restore": "Повернути", "btn_prices": "Курс зараз",

		"done":       "Готово. Графіки можна закрити",
		"watch_up":   "Напишу, коли %s дійде до *%s*.",
		"watch_down": "Напишу, коли %s впаде до *%s*.",
		"watch_both": "Напишу, коли %s дійде до *%s* або впаде до *%s*.",
		"watch_now":  "Зараз %s. Перевіряю кожні 15 секунд.",
		"ask_up":     "А якщо ціна піде вгору?", "ask_down": "А якщо ціна піде вниз?",

		"triggered_up": "%s %s. Дійшов до %s", "triggered_down": "%s %s. Опустився до %s",
		"triggered_price": "Ціна на %s (Київ): *%s*", "triggered_uah": ", це %s",
		"triggered_base": "Коли алерт ставили, було %s.", "triggered_ask": "Стежити далі?",

		"passed":    "%s уже %s: рівень %s пройдено. Обери новий.",
		"too_far":   "*До %s дуже далеко*\nПеревір число або обери рівень.",
		"uah_level": "%s за курсом НБУ %s — це %s.",
		"no_uah":    "Зараз немає курсу гривні. Напиши рівень у доларах.",
		"help":      "Напиши монету й ціну", "help_note": "Я стежу за BTC, ETH, SOL і BNB та напишу, коли ціна дійде до твого рівня.",
		"help_price": "до ціни", "help_percent": "на відсоток від ціни зараз", "help_coin": "курс і готові рівні",
		"undone":      "Скасовано. За цим рівнем більше не стежу.",
		"undone_both": "Скасовано. За цими рівнями більше не стежу.",
		"invalid":     "Формат: `/alerts BTC +7.5`. Монети: BTC, ETH, SOL, BNB. Зростання: 0.01–1000%; падіння: 0.01–99.99%. До двох знаків після крапки.",
		"stale":       "Зараз немає свіжої ціни, тому алерт не створено. Спробуй ще раз за кілька секунд.",
		"limit":       "Усі місця зайняті. Прибери зайвий алерт",
		"full":        "Усі %d місць зайняті", "full_swap": "Прибери один алерт, і я одразу поставлю %s. Ось найдальші від ціни:",
		"full_more": "Щоб поставити обидва рівні, прибери зайві алерти.", "mine_pictured": "На картинці %d найближчих",
		"duplicate": "Такий алерт уже працює.",
		"disabled":  "Нові алерти зараз вимкнено. Раніше створені повідомлення можуть ще доставлятися; їх можна скасувати у списку.",
		"empty":     "Поки що жодного алерта", "canceled": "Алерт скасовано.", "not_found": "Такого активного алерта в цьому чаті немає. Уже надіслане повідомлення не відкликається.",
		"mine": "Мої алерти", "mine_nearest": "Найближче до рівня %s", "mine_only": "До рівня %s ще %s",
		"mine_count": "%s з %s алертів", "mine_left": "ще %s", "mine_gone": "прибрано", "mine_fired": "спрацював, надсилаю",
		"mine_removed": "%s прибрано. Можна повернути", "mine_restored": "%s повернуто. Стежу далі",
	},
	"en": {
		"menu":        "Which level should I watch?",
		"menu_now":    "%s is at %s now",
		"menu_custom": "Your own level: `/alerts %s +7.5`", "menu_text": "Or send your own level: `%s %s` or `%s +7.5%%`",

		"btn_up": "When it rises to %s", "btn_down": "When it falls to %s",
		"btn_both": "Tell me about both", "btn_other": "Another coin", "btn_also": "Also tell me at %s",
		"btn_next": "Next %s", "btn_pullback": "Pullback %s", "btn_rebound": "Rebound %s",
		"btn_cancel": "Cancel", "btn_cancel_both": "Cancel both", "btn_pick": "Pick a level",
		"list": "All alerts", "back": "Back", "btn_new": "New alert", "btn_restore": "Put back", "btn_prices": "Prices now",

		"done":       "Done. You can close the charts",
		"watch_up":   "I'll message you when %s reaches *%s*.",
		"watch_down": "I'll message you when %s falls to *%s*.",
		"watch_both": "I'll message you when %s reaches *%s* or falls to *%s*.",
		"watch_now":  "Now %s. I check every 15 seconds.",
		"ask_up":     "And if the price goes up?", "ask_down": "And if the price goes down?",

		"triggered_up": "%s %s. Reached %s", "triggered_down": "%s %s. Fell to %s",
		"triggered_price": "Price at %s (Kyiv): *%s*", "triggered_uah": ", that is %s",
		"triggered_base": "It was %s when the alert was set.", "triggered_ask": "Keep watching?",

		"passed":    "%s is already at %s: the %s level is behind. Pick a new one.",
		"too_far":   "*%s is very far away*\nCheck the number or pick a level.",
		"uah_level": "%s at the NBU rate of %s is %s.",
		"no_uah":    "There is no hryvnia rate right now. Send the level in dollars.",
		"help":      "Send a coin and a price", "help_note": "I watch BTC, ETH, SOL and BNB and write when the price reaches your level.",
		"help_price": "at a price", "help_percent": "at a percentage from the price now", "help_coin": "the price and ready levels",
		"undone":      "Canceled. I no longer watch this level.",
		"undone_both": "Canceled. I no longer watch these levels.",
		"invalid":     "Format: `/alerts BTC +7.5`. Coins: BTC, ETH, SOL, BNB. Rise: 0.01–1000%; fall: 0.01–99.99%. Up to two decimal places.",
		"stale":       "There is no fresh price right now, so the alert was not created. Try again in a few seconds.",
		"limit":       "All slots are taken. Remove an alert first",
		"full":        "All %d slots are taken", "full_swap": "Remove one alert and I will set %s right away. These are the farthest from the price:",
		"full_more": "To set both levels, remove the alerts you do not need.", "mine_pictured": "The picture shows the %d closest",
		"duplicate": "This alert is already on.",
		"disabled":  "New alerts are turned off right now. Previously queued messages may still be delivered; you can cancel them in the list.",
		"empty":     "No alerts yet", "canceled": "Alert canceled.", "not_found": "There is no such active alert in this chat. Messages already sent cannot be recalled.",
		"mine": "My alerts", "mine_nearest": "%s is closest to its level", "mine_only": "%s is %s away from its level",
		"mine_count": "%s of %s alerts", "mine_left": "%s left", "mine_gone": "removed", "mine_fired": "fired, on its way",
		"mine_removed": "%s removed. You can put it back", "mine_restored": "%s is back. I keep watching",
	},
	"ru": {
		"menu":        "За каким уровнем следить?",
		"menu_now":    "%s сейчас %s",
		"menu_custom": "Свой уровень: `/alerts %s +7.5`", "menu_text": "Или напиши свой уровень: `%s %s` или `%s +7.5%%`",

		"btn_up": "Когда вырастет до %s", "btn_down": "Когда упадёт до %s",
		"btn_both": "Про оба", "btn_other": "Другая монета", "btn_also": "Напиши и про %s",
		"btn_next": "Дальше %s", "btn_pullback": "Откат %s", "btn_rebound": "Отскок %s",
		"btn_cancel": "Отменить", "btn_cancel_both": "Отменить оба", "btn_pick": "Выбрать уровень",
		"list": "Все алерты", "back": "Назад", "btn_new": "Новый алерт", "btn_restore": "Вернуть", "btn_prices": "Курс сейчас",

		"done":       "Готово. Графики можно закрыть",
		"watch_up":   "Напишу, когда %s дойдёт до *%s*.",
		"watch_down": "Напишу, когда %s упадёт до *%s*.",
		"watch_both": "Напишу, когда %s дойдёт до *%s* или упадёт до *%s*.",
		"watch_now":  "Сейчас %s. Проверяю каждые 15 секунд.",
		"ask_up":     "А если цена пойдёт вверх?", "ask_down": "А если цена пойдёт вниз?",

		"triggered_up": "%s %s. Дошёл до %s", "triggered_down": "%s %s. Опустился до %s",
		"triggered_price": "Цена на %s (Киев): *%s*", "triggered_uah": ", это %s",
		"triggered_base": "Когда алерт ставили, было %s.", "triggered_ask": "Следить дальше?",

		"passed":    "%s уже %s: уровень %s пройден. Выбери новый.",
		"too_far":   "*До %s очень далеко*\nПроверь число или выбери уровень.",
		"uah_level": "%s по курсу НБУ %s — это %s.",
		"no_uah":    "Сейчас нет курса гривны. Напиши уровень в долларах.",
		"help":      "Напиши монету и цену", "help_note": "Я слежу за BTC, ETH, SOL и BNB и напишу, когда цена дойдёт до твоего уровня.",
		"help_price": "до цены", "help_percent": "на процент от цены сейчас", "help_coin": "курс и готовые уровни",
		"undone":      "Отменено. За этим уровнем больше не слежу.",
		"undone_both": "Отменено. За этими уровнями больше не слежу.",
		"invalid":     "Формат: `/alerts BTC +7.5`. Монеты: BTC, ETH, SOL, BNB. Рост: 0.01–1000%; падение: 0.01–99.99%. До двух знаков после точки.",
		"stale":       "Сейчас нет свежей цены, поэтому алерт не создан. Попробуй ещё раз через несколько секунд.",
		"limit":       "Все места заняты. Убери лишний алерт",
		"full":        "Все %d мест заняты", "full_swap": "Убери один алерт, и я сразу поставлю %s. Вот самые далёкие от цены:",
		"full_more": "Чтобы поставить оба уровня, убери лишние алерты.", "mine_pictured": "На картинке %d ближайших",
		"duplicate": "Такой алерт уже работает.",
		"disabled":  "Новые алерты сейчас выключены. Сообщения из очереди могут ещё доставляться; их можно отменить в списке.",
		"empty":     "Пока ни одного алерта", "canceled": "Алерт отменён.", "not_found": "Такого активного алерта в этом чате нет. Уже отправленное сообщение не отзывается.",
		"mine": "Мои алерты", "mine_nearest": "Ближе всего к уровню %s", "mine_only": "До уровня %s ещё %s",
		"mine_count": "%s из %s алертов", "mine_left": "ещё %s", "mine_gone": "убран", "mine_fired": "сработал, отправляю",
		"mine_removed": "%s убран. Можно вернуть", "mine_restored": "%s снова в списке. Слежу дальше",
	},
}

func AlertText(lang, key string) string {
	if text := alertMessages[lang][key]; text != "" {
		return text
	}
	return alertMessages["ua"][key]
}

// AlertRange — пара рівнів по обидва боки від поточної ціни.
type AlertRange struct {
	Percent float64
	Up      float64
	Down    float64
}

// Ціна передається в callback, тому алерт ставиться рівно на число з кнопки.
func alertTargetsCallback(prefix, coin string, first, second float64) string {
	return prefix + coin + "_" +
		strconv.FormatFloat(first, 'f', -1, 64) + "_" +
		strconv.FormatFloat(second, 'f', -1, 64)
}

// AlertSetCallback ставить алерт на target; pair — рівень з іншого боку ціни, який бот запропонує наступним.
func AlertSetCallback(coin string, target, pair float64) string {
	return alertTargetsCallback(AlertSetPrefix, coin, target, pair)
}

// AlertBothCallback ставить алерти на обидва рівні одним натисканням.
func AlertBothCallback(coin string, up, down float64) string {
	return alertTargetsCallback(AlertBothPrefix, coin, up, down)
}

// ParseAlertTargets розбирає дані кнопок AlertSetCallback і AlertBothCallback.
func ParseAlertTargets(data, prefix string) (coin string, first, second float64, ok bool) {
	parts := strings.Split(strings.TrimPrefix(data, prefix), "_")
	if !strings.HasPrefix(data, prefix) || len(parts) != 3 ||
		!callbackPricePattern.MatchString(parts[1]) || !callbackPricePattern.MatchString(parts[2]) {
		return "", 0, 0, false
	}
	first, firstErr := strconv.ParseFloat(parts[1], 64)
	second, secondErr := strconv.ParseFloat(parts[2], 64)
	if firstErr != nil || secondErr != nil || first <= 0 || second <= 0 || first == second {
		return "", 0, 0, false
	}
	return parts[0], first, second, true
}

// AlertSwapCallback ставить алерт на target замість алерта id; pair, як і в AlertSetCallback, може бути 0.
func AlertSwapCallback(id int64, coin string, target, pair float64) string {
	return alertTargetsCallback(AlertSwapPrefix+strconv.FormatInt(id, 10)+"_", coin, target, pair)
}

// ParseAlertSwap розбирає дані кнопки AlertSwapCallback.
func ParseAlertSwap(data string) (id int64, coin string, target, pair float64, ok bool) {
	parts := strings.Split(strings.TrimPrefix(data, AlertSwapPrefix), "_")
	if !strings.HasPrefix(data, AlertSwapPrefix) || len(parts) != 4 ||
		!callbackPricePattern.MatchString(parts[2]) || !callbackPricePattern.MatchString(parts[3]) {
		return 0, "", 0, 0, false
	}
	id, idErr := strconv.ParseInt(parts[0], 10, 64)
	target, targetErr := strconv.ParseFloat(parts[2], 64)
	pair, pairErr := strconv.ParseFloat(parts[3], 64)
	ok = idErr == nil && targetErr == nil && pairErr == nil && id > 0 && target > 0 && target != pair
	return id, parts[1], target, pair, ok
}

// AlertUndoCallback скасовує щойно створені алерти.
func AlertUndoCallback(coin string, ids []int64) string {
	data := AlertUndoPrefix + coin
	for _, id := range ids {
		data += "_" + strconv.FormatInt(id, 10)
	}
	return data
}

// ParseAlertUndo розбирає дані кнопки AlertUndoCallback.
func ParseAlertUndo(data string) (coin string, ids []int64, ok bool) {
	parts := strings.Split(strings.TrimPrefix(data, AlertUndoPrefix), "_")
	if !strings.HasPrefix(data, AlertUndoPrefix) || len(parts) < 2 || len(parts) > 3 {
		return "", nil, false
	}
	for _, raw := range parts[1:] {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return "", nil, false
		}
		ids = append(ids, id)
	}
	return parts[0], ids, true
}

func alertButton(lang, key string, rising bool, price float64, data string) tgbotapi.InlineKeyboardButton {
	label := alertArrow(rising) + " " + fmt.Sprintf(AlertText(lang, key), FormatUSD(lang, price))
	return tgbotapi.NewInlineKeyboardButtonData(label, data)
}

// AlertLevelName — рівень зі стрілкою напрямку, наприклад ▲ $68 683.
func AlertLevelName(lang string, rising bool, price float64) string {
	return alertArrow(rising) + thousandsSpace + FormatUSD(lang, price)
}

func alertListButton(lang string) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "list"), AlertListCallback)
}

// StartAlertKeyboard — перший екран: алерт одним натисканням.
func StartAlertKeyboard(lang, coin string, levels AlertRange) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(alertButton(lang, "btn_up", true, levels.Up, AlertSetCallback(coin, levels.Up, levels.Down))),
		tgbotapi.NewInlineKeyboardRow(alertButton(lang, "btn_down", false, levels.Down, AlertSetCallback(coin, levels.Down, levels.Up))),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_both"), AlertBothCallback(coin, levels.Up, levels.Down)),
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_other"), AlertCoinPrefix+coin),
		),
	)
	return &keyboard
}

// AlertLevelsKeyboard — вибір монети й рівня на одному екрані.
func AlertLevelsKeyboard(lang, coin string, ranges []AlertRange) *tgbotapi.InlineKeyboardMarkup {
	coins := make([]tgbotapi.InlineKeyboardButton, 0, len(AlertCoins))
	for _, name := range AlertCoins {
		label := name
		if name == coin {
			label = "• " + name
		}
		coins = append(coins, tgbotapi.NewInlineKeyboardButtonData(label, AlertCoinPrefix+name))
	}
	rows := [][]tgbotapi.InlineKeyboardButton{coins}
	for _, levels := range ranges {
		label := func(rising bool, price float64) string {
			return fmt.Sprintf("%s %s%% · %s", alertArrow(rising), trimPercent(levels.Percent), FormatUSD(lang, price))
		}
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(label(true, levels.Up), AlertSetCallback(coin, levels.Up, levels.Down)),
			tgbotapi.NewInlineKeyboardButtonData(label(false, levels.Down), AlertSetCallback(coin, levels.Down, levels.Up)),
		))
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		alertListButton(lang),
		tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "back"), AlertHomeCallback),
	))
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return &keyboard
}

// AlertCreatedKeyboard — дії після створення. Якщо created і pair задані, пропонує рівень з іншого боку ціни.
func AlertCreatedKeyboard(lang, coin string, ids []int64, created, pair float64) *tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	if created > 0 && pair > 0 {
		rising := pair > created
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			alertButton(lang, "btn_also", rising, pair, AlertBothCallback(coin, max(created, pair), min(created, pair)))))
	}
	cancel := "btn_cancel"
	if len(ids) > 1 {
		cancel = "btn_cancel_both"
	}
	rows = append(rows,
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, cancel), AlertUndoCallback(coin, ids)),
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_other"), AlertCoinPrefix+coin),
		),
		tgbotapi.NewInlineKeyboardRow(alertListButton(lang)),
	)
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return &keyboard
}

// AlertTriggeredKeyboard — продовження після спрацювання: той самий рух далі або розворот.
func AlertTriggeredKeyboard(lang, coin string, rising bool, levels AlertRange) *tgbotapi.InlineKeyboardMarkup {
	up := AlertSetCallback(coin, levels.Up, levels.Down)
	down := AlertSetCallback(coin, levels.Down, levels.Up)
	row := tgbotapi.NewInlineKeyboardRow(
		alertButton(lang, "btn_next", true, levels.Up, up),
		alertButton(lang, "btn_pullback", false, levels.Down, down),
	)
	if !rising {
		row = tgbotapi.NewInlineKeyboardRow(
			alertButton(lang, "btn_next", false, levels.Down, down),
			alertButton(lang, "btn_rebound", true, levels.Up, up),
		)
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(row)
	return &keyboard
}

// MyAlert — кнопка алерта на екрані «Мої алерти».
type MyAlert struct {
	ID      int64
	Name    string
	Removed bool
}

// MyAlertsKeyboard прибирає або повертає алерти на місці. canCreate = false ховає дії, що ставлять алерт.
func MyAlertsKeyboard(lang string, alerts []MyAlert, canCreate, canInvite bool) *tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	if canCreate {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_new"), AlertCoinPrefix+AlertCoins[0])))
	}
	// Назви з ціною довші, тому в рядку їх менше.
	perRow := 3
	var buttons []tgbotapi.InlineKeyboardButton
	for _, alert := range alerts {
		if strings.Contains(alert.Name, " ") {
			perRow = 2
		}
		id := strconv.FormatInt(alert.ID, 10)
		if !alert.Removed {
			buttons = append(buttons, tgbotapi.NewInlineKeyboardButtonData("✕ "+alert.Name, AlertDeletePrefix+id))
		} else if canCreate {
			buttons = append(buttons, tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_restore"), AlertRestorePrefix+id))
		}
	}
	for len(buttons) > 0 {
		size := min(perRow, len(buttons))
		rows = append(rows, buttons[:size:size])
		buttons = buttons[size:]
	}
	if canInvite {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(inviteButton(lang)))
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_prices"), AlertHomeCallback),
		tgbotapi.NewInlineKeyboardButtonData(Text(lang, "btn_upd"), AlertListCallback),
	))
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	return &keyboard
}

// AlertCanceledKeyboard — вихід зі скасованого алерта до нового вибору.
func AlertCanceledKeyboard(lang, coin string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_pick"), AlertCoinPrefix+coin),
		alertListButton(lang),
	))
	return &keyboard
}

// HelpKeyboard — куди перейти, якщо писати не хочеться.
func HelpKeyboard(lang string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_new"), AlertCoinPrefix+AlertCoins[0]),
			tgbotapi.NewInlineKeyboardButtonData(AlertText(lang, "btn_prices"), AlertHomeCallback),
		),
		tgbotapi.NewInlineKeyboardRow(settingsButton(lang)),
	)
	return &keyboard
}

// AlertListKeyboard — лише перехід до списку: для вимкнених алертів і перевищеного ліміту.
func AlertListKeyboard(lang string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(alertListButton(lang)))
	return &keyboard
}

// AlertHomeKeyboard повторює перший екран, коли на ньому ще не було цін.
func AlertHomeKeyboard(lang string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(Text(lang, "btn_upd"), AlertHomeCallback),
	))
	return &keyboard
}

// AlertRetryKeyboard повторює показ рівнів зі свіжою ціною.
func AlertRetryKeyboard(lang, coin string) *tgbotapi.InlineKeyboardMarkup {
	keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData(Text(lang, "btn_upd"), AlertCoinPrefix+coin),
	))
	return &keyboard
}
