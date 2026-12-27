package telegram

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const (
	InvitePrefix   = "invite_"
	InviteCallback = "invite_menu"
)

var inviteMessages = map[string]map[string]string{
	"ua": {
		"title": "Подаруй другові %d місць для алертів", "reward": "Тобі теж додам %d, щойно він поставить свій перший.",
		"reward_max": "У тебе вже максимум, %d місць. Друг свої отримає.",
		"stats":      "Друзів з алертом: %d. Твоїх місць: %d з %d.", "link": "Твоє посилання:",
		"share_card":  "CryptoPulse пише, щойно ціна дійде до твого рівня. За кнопкою нижче буде 15 місць для алертів замість 10.",
		"share_alert": "CryptoPulse пише, щойно ціна дійде до твого рівня. За цим посиланням буде 15 місць для алертів замість 10.",
		"btn_forward": "Переслати другу", "btn_too": "Стежити за %s теж",
		"btn_send": "Надіслати другові", "btn_invite": "Поклич друга", "btn_places": "+%d місць: поклич друга",
		"share":  "CryptoPulse пише, коли біткоїн дійде до твого рівня. За цим посиланням буде 15 місць для алертів замість 10.",
		"gifted": "Друг подарував тобі %d місць", "gifted_note": "Можна стежити за %d рівнями замість %d.",
		"too_late": "Подарунок діє лише для нових користувачів. Поклич друга сам: /invite",
		"earned":   "Друг поставив перший алерт", "earned_note": "Додав тобі %d місць: тепер їх %d.",
		"private_only": "Запрошення працюють в особистому чаті з ботом.",
	},
	"en": {
		"title": "Give a friend %d alert slots", "reward": "You get %d too as soon as they set their first alert.",
		"reward_max": "You already have the maximum, %d slots. Your friend still gets theirs.",
		"stats":      "Friends with an alert: %d. Your slots: %d of %d.", "link": "Your link:",
		"share_card":  "CryptoPulse writes as soon as the price reaches your level. The button below gives you 15 alert slots instead of 10.",
		"share_alert": "CryptoPulse writes as soon as the price reaches your level. This link gives you 15 alert slots instead of 10.",
		"btn_forward": "Forward to a friend", "btn_too": "Watch %s too",
		"btn_send": "Send to a friend", "btn_invite": "Invite a friend", "btn_places": "+%d slots: invite a friend",
		"share":  "CryptoPulse writes when bitcoin reaches your level. This link gives you 15 alert slots instead of 10.",
		"gifted": "A friend gave you %d slots", "gifted_note": "You can watch %d levels instead of %d.",
		"too_late": "The gift is for new users only. Invite a friend yourself: /invite",
		"earned":   "Your friend set their first alert", "earned_note": "You get %d slots: now you have %d.",
		"private_only": "Invites work in a private chat with the bot.",
	},
	"ru": {
		"title": "Подари другу %d мест для алертов", "reward": "Тебе тоже добавлю %d, как только он поставит свой первый.",
		"reward_max": "У тебя уже максимум, %d мест. Друг свои получит.",
		"stats":      "Друзей с алертом: %d. Твоих мест: %d из %d.", "link": "Твоя ссылка:",
		"share_card":  "CryptoPulse пишет, как только цена дойдёт до твоего уровня. По кнопке ниже будет 15 мест для алертов вместо 10.",
		"share_alert": "CryptoPulse пишет, как только цена дойдёт до твоего уровня. По этой ссылке будет 15 мест для алертов вместо 10.",
		"btn_forward": "Переслать другу", "btn_too": "Следить за %s тоже",
		"btn_send": "Отправить другу", "btn_invite": "Позови друга", "btn_places": "+%d мест: позови друга",
		"share":  "CryptoPulse пишет, когда биткоин дойдёт до твоего уровня. По этой ссылке будет 15 мест для алертов вместо 10.",
		"gifted": "Друг подарил тебе %d мест", "gifted_note": "Можно следить за %d уровнями вместо %d.",
		"too_late": "Подарок действует только для новых пользователей. Позови друга сам: /invite",
		"earned":   "Друг поставил первый алерт", "earned_note": "Добавил тебе %d мест: теперь их %d.",
		"private_only": "Приглашения работают в личном чате с ботом.",
	},
}

// InviteText повертає текст запрошень або український fallback.
func InviteText(lang, key string) string {
	if text := inviteMessages[lang][key]; text != "" {
		return text
	}
	return inviteMessages["ua"][key]
}

func inviteButton(lang string) Button {
	return newButton(InviteText(lang, "btn_invite"), InviteCallback)
}

func urlButton(label, link string) Button {
	return Button{InlineKeyboardButton: tgbotapi.NewInlineKeyboardButtonURL(label, link)}
}

// shareURL відкриває вибір чату з готовим текстом. Telegram показує + у тексті буквально, тому пробіл кодуємо як %20.
func shareURL(text, link string) string {
	return "https://t.me/share/url?" + strings.ReplaceAll(url.Values{"url": {link}, "text": {text}}.Encode(), "+", "%20")
}

const shareQueryPrefix = "alert "

// ShareCardButton відкриває вибір чату, а бот підставляє туди картку алерта.
func ShareCardButton(lang string, alertID int64) *Button {
	query := shareQueryPrefix + strconv.FormatInt(alertID, 10)
	return &Button{InlineKeyboardButton: tgbotapi.InlineKeyboardButton{Text: InviteText(lang, "btn_forward"), SwitchInlineQuery: &query}}
}

// ParseShareQuery читає запит, який надсилає ShareCardButton.
func ParseShareQuery(query string) (alertID int64, ok bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(query), shareQueryPrefix)
	if !ok {
		return 0, false
	}
	alertID, err := strconv.ParseInt(raw, 10, 64)
	return alertID, err == nil && alertID > 0
}

// ShareLinkButton пересилає те саме словами й посиланням, коли картку підставити не можна.
func ShareLinkButton(lang, heading, link string) *Button {
	button := urlButton(InviteText(lang, "btn_forward"), shareURL(heading+"\n"+InviteText(lang, "share_alert"), link))
	return &button
}

// FriendKeyboard бачить друг під пересланою карткою.
func FriendKeyboard(lang, coin, link string) *Keyboard {
	return newKeyboard(buttonRow(primary(urlButton(fmt.Sprintf(InviteText(lang, "btn_too"), coin), link))))
}

// InviteKeyboard відкриває вибір чату в Telegram із готовим текстом і посиланням.
func InviteKeyboard(lang, link string) *Keyboard {
	return newKeyboard(
		buttonRow(primary(urlButton(InviteText(lang, "btn_send"), shareURL(InviteText(lang, "share"), link)))),
		buttonRow(newButton(AlertText(lang, "mine"), AlertListCallback), settingsButton(lang)),
	)
}

// InviteEarnedKeyboard — що зробити з новими місцями.
func InviteEarnedKeyboard(lang string) *Keyboard {
	return newKeyboard(buttonRow(
		primary(newButton(AlertText(lang, "btn_new"), AlertCoinPrefix+AlertCoins[0])), inviteButton(lang)))
}

// SwapOption — алерт, який можна прибрати, щоб звільнити місце.
type SwapOption struct {
	Label    string
	Callback string
}

// LimitKeyboard — вихід, коли всі місця зайняті: замінити алерт, отримати нові місця або відкрити список.
func LimitKeyboard(lang string, options []SwapOption, gift int) *Keyboard {
	var rows [][]Button
	for _, option := range options {
		rows = append(rows, buttonRow(newButton("✕ "+option.Label, option.Callback)))
	}
	if gift > 0 {
		rows = append(rows, buttonRow(
			primary(newButton(fmt.Sprintf(InviteText(lang, "btn_places"), gift), InviteCallback))))
	}
	rows = append(rows, buttonRow(alertListButton(lang)))
	return newKeyboard(rows...)
}
