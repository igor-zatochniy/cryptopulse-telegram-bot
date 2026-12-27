package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// menuLocales — мови застосунку Telegram, для яких бот задає меню й профіль; порожній код означає решту мов.
var menuLocales = []struct{ code, lang string }{{"", "ua"}, {"uk", "ua"}, {"en", "en"}, {"ru", "ru"}}

// syncProfile ставить тексти профілю. Спершу читаємо чинні: Telegram обмежує часті зміни.
func (a *App) syncProfile(ctx context.Context) {
	if !a.priceAlertsEnabled {
		return // Тексти обіцяють алерти.
	}
	for _, locale := range menuLocales {
		profile := apptelegram.BotProfile(locale.lang)
		for _, field := range []struct{ method, name, text string }{
			{"MyShortDescription", "short_description", profile.About},
			{"MyDescription", "description", profile.Description},
		} {
			if ctx.Err() != nil {
				return
			}
			if err := a.syncProfileText(field.method, field.name, locale.code, field.text); err != nil {
				slog.Warn("failed to update Telegram bot profile", "field", field.name, "language", locale.code, "error", a.safeTelegramError(err))
				return
			}
		}
	}
}

func (a *App) syncProfileText(method, name, language, text string) error {
	params := tgbotapi.Params{}
	params.AddNonEmpty("language_code", language)
	response, err := a.bot.MakeRequest("get"+method, params)
	if err != nil {
		return err
	}
	var current map[string]string
	if err := json.Unmarshal(response.Result, &current); err != nil {
		return err
	}
	if current[name] == text {
		return nil
	}
	params[name] = text
	_, err = a.bot.MakeRequest("set"+method, params)
	return err
}

// Оновлюємо лише default scope; власні команди й спеціальні chat scopes не видаляємо.
func (a *App) syncCommandMenu(ctx context.Context) {
	if !a.priceAlertsEnabled {
		return
	}
	scope := tgbotapi.NewBotCommandScopeDefault()
	for _, locale := range menuLocales {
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
