package app

import (
	"context"
	"log/slog"
	"slices"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Оновлюємо лише default scope; власні команди й спеціальні chat scopes не видаляємо.
func (a *App) syncCommandMenu(ctx context.Context) {
	if !a.priceAlertsEnabled {
		return
	}
	scope := tgbotapi.NewBotCommandScopeDefault()
	var defaults []tgbotapi.BotCommand
	ukrainian := menuCommands("Мої алерти", "Налаштування", "Що можна написати")
	for _, locale := range []struct {
		code    string
		managed []tgbotapi.BotCommand
	}{
		{"", ukrainian},
		{"uk", ukrainian},
		{"en", menuCommands("My alerts", "Settings", "What you can send")},
		{"ru", menuCommands("Мои алерты", "Настройки", "Что можно написать")},
	} {
		if ctx.Err() != nil {
			return
		}
		commands, err := a.bot.GetMyCommandsWithConfig(tgbotapi.NewGetMyCommandsWithScopeAndLanguage(scope, locale.code))
		if err != nil {
			slog.Warn("failed to read Telegram command menu", "language", locale.code, "error", a.safeTelegramError(err))
			return
		}
		if len(commands) == 0 {
			commands = append([]tgbotapi.BotCommand(nil), defaults...)
		}
		if len(commands) == 0 {
			commands = []tgbotapi.BotCommand{
				{Command: "start", Description: "Start"}, {Command: "price", Description: "Current prices"},
				{Command: "subscribe", Description: "Subscribe"}, {Command: "unsubscribe", Description: "Unsubscribe"},
				{Command: "interval", Description: "Update interval"}, {Command: "language", Description: "Language"},
			}
		}
		commands = withMenuCommands(commands, locale.managed)
		if len(commands) > 100 {
			slog.Warn("Telegram command menu is full; add new commands manually", "language", locale.code)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if _, err := a.bot.Request(tgbotapi.NewSetMyCommandsWithScopeAndLanguage(scope, locale.code, commands...)); err != nil {
			slog.Warn("failed to update Telegram command menu", "language", locale.code, "error", a.safeTelegramError(err))
			return
		}
		if locale.code == "" {
			defaults = commands
		}
	}
}

func menuCommands(alerts, settings, help string) []tgbotapi.BotCommand {
	return []tgbotapi.BotCommand{
		{Command: "alerts", Description: alerts}, {Command: "settings", Description: settings}, {Command: "help", Description: help},
	}
}

// withMenuCommands оновлює описи керованих команд і додає відсутні; решту меню не змінює.
func withMenuCommands(commands, managed []tgbotapi.BotCommand) []tgbotapi.BotCommand {
	result := append([]tgbotapi.BotCommand(nil), commands...)
	for _, command := range managed {
		index := slices.IndexFunc(result, func(existing tgbotapi.BotCommand) bool { return existing.Command == command.Command })
		if index < 0 {
			result = append(result, command)
			continue
		}
		result[index].Description = command.Description
	}
	return result
}
