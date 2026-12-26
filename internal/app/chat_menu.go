package app

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	chatMenuSyncInterval = time.Minute
	chatMenuBatchLimit   = 50
)

// chatMenuVersion змінюється разом із мовою, складом або описами команд.
func chatMenuVersion(lang string) string {
	hash := fnv.New32a()
	for _, command := range menuCommands(lang) {
		_, _ = hash.Write([]byte(command.Command + "\x00" + command.Description + "\x00"))
	}
	return fmt.Sprintf("%s-%08x", lang, hash.Sum32())
}

// startChatMenuSync доводить меню чатів до вибраної мови: після релізу, збою Telegram або перенесення групи.
func (a *App) startChatMenuSync(ctx context.Context) {
	ticker := time.NewTicker(chatMenuSyncInterval)
	defer ticker.Stop()
	for {
		a.syncChatMenus(ctx, 0)
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// syncChatMenus ставить меню команд мовою бота в чаті. Без цього Telegram вибирає мову меню за мовою застосунку,
// навіть якщо людина вибрала в боті іншу. chatID = 0 обробляє всі чати, меню яких застаріло.
func (a *App) syncChatMenus(ctx context.Context, chatID int64) {
	if !a.priceAlertsEnabled {
		return
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(dbCtx, `SELECT chat_id, language_code FROM subscribers
		WHERE ($1::bigint = 0 OR chat_id = $1) AND menu_version IS DISTINCT FROM
			CASE language_code WHEN 'en' THEN $2::text WHEN 'ru' THEN $3::text ELSE $4::text END
		ORDER BY chat_id LIMIT $5`,
		chatID, chatMenuVersion("en"), chatMenuVersion("ru"), chatMenuVersion("ua"), chatMenuBatchLimit)
	if err != nil {
		slog.Warn("failed to find outdated chat menus", "error", err)
		return
	}
	defer rows.Close()
	languages := make(map[int64]string)
	for rows.Next() {
		var id int64
		var lang string
		if err := rows.Scan(&id, &lang); err != nil {
			slog.Warn("failed to read an outdated chat menu", "error", err)
			return
		}
		languages[id] = lang
	}
	if err := rows.Err(); err != nil {
		slog.Warn("failed to read outdated chat menus", "error", err)
		return
	}
	for id, lang := range languages {
		if ctx.Err() != nil || !a.setChatMenu(ctx, id, lang) {
			return
		}
	}
}

// setChatMenu повертає false, якщо Telegram або БД тимчасово недоступні: решту чатів обробить наступний цикл.
func (a *App) setChatMenu(ctx context.Context, chatID int64, lang string) bool {
	_, err := a.bot.Request(tgbotapi.NewSetMyCommandsWithScope(tgbotapi.NewBotCommandScopeChat(chatID), menuCommands(lang)...))
	// Для чату, який заблокував бота або зник, повтор марний.
	if err != nil && !apptelegram.IsRejectedRequest(err) && !apptelegram.IsPermanentSendError(err) {
		slog.Warn("failed to set chat menu", "chat_id", chatID, "error", a.safeTelegramError(err))
		return false
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Мову могли змінити, поки тривав запит: тоді версія не збігається, і меню оновиться ще раз.
	if _, err := a.db.ExecContext(dbCtx, `UPDATE subscribers SET menu_version = $2 WHERE chat_id = $1`, chatID, chatMenuVersion(lang)); err != nil {
		slog.Warn("failed to remember chat menu", "chat_id", chatID, "error", err)
		return false
	}
	return true
}
