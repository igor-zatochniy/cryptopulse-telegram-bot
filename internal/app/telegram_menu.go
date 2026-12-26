package app

import (
	"context"
	"log/slog"
	"slices"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// Оновлюємо лише default scope; власні команди й спеціальні chat scopes не видаляємо.
func (a *App) syncCommandMenu(ctx context.Context) {
	if !a.priceAlertsEnabled {
		return
	}
	scope := tgbotapi.NewBotCommandScopeDefault()
	for _, locale := range []struct{ code, lang string }{
		{"", "ua"}, {"uk", "ua"}, {"en", "en"}, {"ru", "ru"},
	} {
		if ctx.Err() != nil {
			return
		}
		commands, err := a.bot.GetMyCommandsWithConfig(tgbotapi.NewGetMyCommandsWithScopeAndLanguage(scope, locale.code))
		if err != nil {
			slog.Warn("failed to read Telegram command menu", "language", locale.code, "error", a.safeTelegramError(err))
			return
		}
		commands = withMenuCommands(commands, menuCommands(locale.lang))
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
	}
}

// retiredMenuCommands працюють далі, але з меню прибрані: усе це є в налаштуваннях.
var retiredMenuCommands = []string{"start", "invite", "subscribe", "unsubscribe", "interval", "language"}

func menuCommands(lang string) []tgbotapi.BotCommand {
	names := []string{"new", "alerts", "price", "settings", "help"}
	commands := make([]tgbotapi.BotCommand, len(names))
	for i, name := range names {
		commands[i] = tgbotapi.BotCommand{Command: name, Description: apptelegram.CommandDescription(lang, name)}
	}
	return commands
}

// withMenuCommands ставить команди бота першими й однаковою мовою; додані вручну лишаються після них.
func withMenuCommands(existing, managed []tgbotapi.BotCommand) []tgbotapi.BotCommand {
	result := slices.Clone(managed)
	for _, command := range existing {
		if !slices.Contains(retiredMenuCommands, command.Command) &&
			!slices.ContainsFunc(managed, func(own tgbotapi.BotCommand) bool { return own.Command == command.Command }) {
			result = append(result, command)
		}
	}
	return result
}
