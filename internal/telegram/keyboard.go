package telegram

import tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

// Button доповнює кнопку з бібліотеки кольором, якого бібліотека ще не знає (Bot API 9.4).
type Button struct {
	tgbotapi.InlineKeyboardButton
	Style string `json:"style,omitempty"`
}

// Keyboard — кнопки під повідомленням.
type Keyboard struct {
	InlineKeyboard [][]Button `json:"inline_keyboard"`
}

func newButton(label, callback string) Button {
	return Button{InlineKeyboardButton: tgbotapi.NewInlineKeyboardButtonData(label, callback)}
}

// primary робить кнопку синьою. На екрані вона одна: наступний крок, якого більшість і чекає.
// Застосунки, які не знають кольорів, показують звичайну кнопку.
func primary(button Button) Button {
	button.Style = "primary"
	return button
}

func buttonRow(buttons ...Button) []Button { return buttons }

func newKeyboard(rows ...[]Button) *Keyboard { return &Keyboard{InlineKeyboard: rows} }
