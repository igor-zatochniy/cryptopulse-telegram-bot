package app

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func (a *App) processTelegramUpdateWithDB(
	ctx context.Context,
	db databaseExecutor,
	update tgbotapi.Update,
) (processErr error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	update = withEditedMessage(update)

	if update.CallbackQuery != nil {
		if update.CallbackQuery.Message == nil {
			slog.Warn(
				"received inline callback query without message context object",
				"callback_id",
				update.CallbackQuery.ID,
			)
			return
		}

		data := update.CallbackQuery.Data
		chatID := update.CallbackQuery.Message.Chat.ID
		callbackID := update.CallbackQuery.ID

		if strings.HasPrefix(data, "setlang_") {
			newLang := data[8:]

			if !apptelegram.AllowedLanguage(newLang) {
				slog.Error(
					"invalid language selection",
					"chat_id",
					chatID,
					"payload",
					newLang,
				)
				a.answerCallback(ctx, callbackID, "Invalid Language")
				return
			}

			if err := a.saveChatSetting(ctx, db, chatID, newLang, "language_code", newLang); err != nil {
				appmetrics.DBOperationsTotal.WithLabelValues("set_language", "error").Inc()
				slog.Error(
					"failed to save language settings",
					"chat_id",
					chatID,
					"error",
					err,
				)
				a.answerCallback(ctx, callbackID, "Error")
				a.sendSafeMessage(ctx, chatID, apptelegram.Text("ua", "db_err"), nil)
				return err
			}

			appmetrics.DBOperationsTotal.WithLabelValues("set_language", "success").Inc()
			a.acknowledgeCallback(ctx, callbackID)
			reply, err := a.settingsScreen(ctx, db, chatID, newLang)
			if err != nil {
				return err
			}
			a.replaceScreen(ctx, update.CallbackQuery.Message, reply)
			return nil
		}

		lang := a.getLangWithDB(ctx, db, chatID)
		if strings.HasPrefix(data, "alerts_") {
			return a.handlePriceAlertCallback(ctx, db, update, lang)
		}
		if strings.HasPrefix(data, apptelegram.DigestPrefix) {
			return a.handleDigestCallback(ctx, db, update.CallbackQuery, lang)
		}
		if strings.HasPrefix(data, apptelegram.SettingsPrefix) {
			return a.handleSettingsCallback(ctx, db, update.CallbackQuery, lang)
		}
		if strings.HasPrefix(data, apptelegram.InvitePrefix) {
			return a.handleInviteCallback(ctx, db, update.CallbackQuery, lang)
		}
		if strings.HasPrefix(data, apptelegram.StatsPrefix) {
			return a.handleStatsCallback(ctx, db, update.CallbackQuery, lang)
		}

		if strings.HasPrefix(data, "int_") {
			minutes, err := strconv.Atoi(data[4:])
			if err != nil || minutes < 1 || minutes > 1440 {
				// Передаємо створену групу як атрибут у метод Warn
				slog.Warn("callback data validation failed",
					slog.Group("security_alert",
						slog.String("reason", "malicious_callback_range_violation"),
						slog.Int64("chat_id", chatID),
						slog.String("payload", data),
					),
				)
				a.answerCallback(ctx, callbackID, "Invalid Range")
				return
			}

			result, err := db.ExecContext(ctx, "UPDATE subscribers SET interval_minutes = $1, digest_minute = NULL, last_sent = NOW() WHERE chat_id = $2 AND is_subscribed = TRUE", minutes, chatID)
			if err != nil {
				appmetrics.DBOperationsTotal.WithLabelValues("update_interval", "error").Inc()
				slog.Error(
					"failed to update notification frequency interval",
					"chat_id",
					chatID,
					"error",
					err,
				)
				a.answerCallback(ctx, callbackID, "Error")
				a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "db_err"), nil)
				return err
			}

			affectedRows, err := result.RowsAffected()
			if err != nil {
				appmetrics.DBOperationsTotal.WithLabelValues("update_interval", "error").Inc()
				slog.Error(
					"failed to inspect interval update result",
					"chat_id",
					chatID,
					"error",
					err,
				)
				a.answerCallback(ctx, callbackID, "Error")
				a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "db_err"), nil)
				return err
			}

			if affectedRows == 0 {
				appmetrics.DBOperationsTotal.WithLabelValues("update_interval", "inactive").Inc()
				slog.Info("interval update rejected for inactive subscriber", "chat_id", chatID)
				a.answerCallback(ctx, callbackID, apptelegram.Text(lang, "subscribe_first"))
				a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "subscribe_first"), nil)
				return
			}

			appmetrics.DBOperationsTotal.WithLabelValues("update_interval", "success").Inc()
			a.acknowledgeCallback(ctx, callbackID)
			a.replaceScreen(ctx, update.CallbackQuery.Message, screen{
				text: fmt.Sprintf(apptelegram.Text(lang, "interval_set"), apptelegram.FormatInterval(lang, minutes)), keyboard: apptelegram.IntervalSetKeyboard(lang),
			})
			return
		}

		if data == "refresh_price" {
			a.replaceScreen(ctx, update.CallbackQuery.Message, a.startScreen(chatID, lang, time.Now().UTC()))
			a.acknowledgeCallback(ctx, callbackID)
		}
		return
	}

	if update.Message == nil || !a.acceptsTelegramCommand(update.Message) {
		return
	}
	chatID := update.Message.Chat.ID
	if newChatID := update.Message.MigrateToChatID; newChatID != 0 && newChatID != chatID {
		return migrateTelegramChat(ctx, db, chatID, newChatID)
	}
	lang := a.getLangWithDB(ctx, db, chatID)

	if isPrivateMessage(update.Message) {
		if update.Message.Text == "" {
			a.sendScreen(ctx, chatID, a.helpScreen(chatID, lang, "only_text"))
			return nil
		}
		reply, err := a.textRequestScreen(ctx, db, int64(update.UpdateID), chatID, lang, update.Message.Text)
		if err != nil {
			return err
		}
		if update.EditedMessage != nil {
			replaced, err := a.replaceEditedAlerts(ctx, db, int64(update.UpdateID), chatID, update.Message.MessageID)
			if err != nil {
				return err
			}
			if replaced {
				reply.addNote(apptelegram.AlertText(lang, "replaced"))
			}
		}
		a.sendScreen(ctx, chatID, reply)
		return nil
	}

	cmd := strings.ToLower(update.Message.Command())
	// У групі команда без @імені могла бути для іншого бота.
	addressed := chatID > 0 || strings.Contains(update.Message.CommandWithAt(), "@")
	switch {
	case cmd == "stats" && !a.isOwner(chatID):
		cmd = "" // Для всіх, крім власника, такої команди немає.
	case cmd == "stop" && !addressed:
		return nil
	}
	switch cmd {
	case "settings":
		reply, err := a.settingsScreen(ctx, db, chatID, lang)
		if err != nil {
			return err
		}
		a.sendScreen(ctx, chatID, reply)
	case "help":
		a.sendScreen(ctx, chatID, a.helpScreen(chatID, lang, "help"))
	case "new":
		if !a.priceAlertsEnabled {
			a.sendScreen(ctx, chatID, alertsDisabledScreen(lang))
			return nil
		}
		a.sendScreen(ctx, chatID, a.alertLevelsScreen(chatID, lang, startCoin+"USDT", "", time.Now().UTC()))
	case "alerts", "allerts":
		return a.handlePriceAlertCommand(ctx, db, update, lang)
	case "start":
		own := lang
		if update.Message.From != nil {
			own = apptelegram.LanguageOf(update.Message.From.LanguageCode)
		}
		reply, err := a.startCommandScreen(ctx, db, chatID, lang, own, update.Message.CommandArguments())
		if err != nil {
			return err
		}
		a.sendScreen(ctx, chatID, reply)
	case "invite":
		reply, err := a.inviteScreen(ctx, db, chatID, lang)
		if err != nil {
			return err
		}
		a.sendScreen(ctx, chatID, reply)
	case "stats":
		reply, err := a.statsScreen(ctx, db, lang, defaultStatsDays)
		if err != nil {
			return err
		}
		a.sendScreen(ctx, chatID, reply)
	case "language":
		a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "lang_sel"), apptelegram.LanguageKeyboard(lang))
	case "subscribe":
		if err := a.subscribe(ctx, db, chatID, lang); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("subscribe", "error").Inc()
			slog.Error("subscriber activation failed", "chat_id", chatID, "error", err)
			a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "db_err"), nil)
			return err
		}
		appmetrics.DBOperationsTotal.WithLabelValues("subscribe", "success").Inc()
		reply, err := a.subscriptionScreen(ctx, db, chatID, lang)
		if err != nil {
			return err
		}
		// Перше зведення прийде лише у вибраний час, тому одразу показуємо, який воно має вигляд.
		if now := time.Now().UTC(); a.pricesFresh(now) {
			reply.card = a.digestCard(lang, reply.text, now)
		}
		a.sendScreen(ctx, chatID, reply)
	case "unsubscribe":
		if err := a.unsubscribe(ctx, db, chatID); err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("unsubscribe", "error").Inc()
			slog.Error("deactivation sql command failed", "chat_id", chatID, "error", err)
			a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "db_err"), nil)
			return err
		}
		appmetrics.DBOperationsTotal.WithLabelValues("unsubscribe", "success").Inc()
		a.sendScreen(ctx, chatID, a.subscriptionOffScreen(lang))
	case "stop":
		reply, err := a.stopScreen(ctx, db, chatID, lang)
		if err != nil {
			return err
		}
		a.sendScreen(ctx, chatID, reply)
	case "interval", "time":
		reply, err := a.scheduleCommandScreen(ctx, db, chatID, lang, strings.TrimSpace(update.Message.CommandArguments()))
		if err != nil {
			slog.Error("failed to process schedule settings", "chat_id", chatID, "error", err)
			a.sendSafeMessage(ctx, chatID, apptelegram.Text(lang, "db_err"), nil)
			return err
		}
		a.sendScreen(ctx, chatID, reply)
	case "price":
		a.sendScreen(ctx, chatID, a.startScreen(chatID, lang, time.Now().UTC()))
	default:
		if addressed {
			a.sendScreen(ctx, chatID, a.helpScreen(chatID, lang, "no_command"))
		}
	}

	return nil
}

func (a *App) acceptsTelegramCommand(message *tgbotapi.Message) bool {
	if message == nil {
		return true
	}
	_, recipient, addressed := strings.Cut(message.CommandWithAt(), "@")
	return !addressed || (a.bot != nil && strings.EqualFold(recipient, a.bot.Self.UserName))
}

func (a *App) unsubscribe(ctx context.Context, db databaseExecutor, chatID int64) error {
	if _, err := db.ExecContext(
		ctx,
		`UPDATE subscribers
		 SET is_subscribed = FALSE,
		     cron_claimed_until = NULL,
		     delivery_suspended_until = NULL
		 WHERE chat_id = $1`,
		chatID,
	); err != nil {
		return err
	}

	if _, err := db.ExecContext(
		ctx,
		`UPDATE notification_jobs
		 SET status = 'canceled',
		     canceled_at = NOW(),
		     claim_token = NULL,
		     claimed_until = NULL,
		     last_error = 'subscription canceled',
		     updated_at = NOW()
		 WHERE chat_id = $1
		 AND kind = 'scheduled'
		 AND status IN ('pending', 'sending')`,
		chatID,
	); err != nil {
		return err
	}

	return nil
}
