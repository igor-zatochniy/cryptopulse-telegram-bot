package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	basePlaces = 10
	// giftPlaces отримує запрошений одразу, а той, хто запросив, — після першого алерта друга.
	giftPlaces = 5
	maxPlaces  = 30

	sourceDirect = "direct"
	sourceFriend = "friend"
	invitePrefix = "ref_"
)

var (
	sourcePattern     = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	inviteCodePattern = regexp.MustCompile(`^[a-z2-7]{10}$`)
)

// inviteStats — подарунки чату: received отримано від друга, friends — скільки власних друзів уже поставили алерт.
type inviteStats struct {
	received int
	friends  int
}

func (s inviteStats) places() int {
	return min(maxPlaces, basePlaces+giftPlaces*(s.received+s.friends))
}

func loadInviteStats(ctx context.Context, db databaseExecutor, chatID int64) (inviteStats, error) {
	var stats inviteStats
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE chat_id = $1), COUNT(*) FILTER (WHERE invited_by = $1)
		FROM chat_sources WHERE (chat_id = $1 AND invited_by IS NOT NULL) OR (invited_by = $1 AND first_alert_at IS NOT NULL)`,
		chatID).Scan(&stats.received, &stats.friends)
	return stats, err
}

// startOrigin — що дало посилання, за яким людина відкрила бота.
type startOrigin struct {
	first   bool // людина відкрила бота вперше
	gifted  bool // новачок за запрошенням: місця вже додано
	tooLate bool // запрошення відкрив той, хто вже користується ботом
}

// recordStart запам'ятовує мітку лише з першого /start: пізніші посилання джерело не змінюють.
func (a *App) recordStart(ctx context.Context, db databaseExecutor, chatID int64, payload string) (startOrigin, error) {
	if chatID <= 0 {
		return startOrigin{}, nil
	}
	source, invitedBy := sourceDirect, sql.NullInt64{}
	payload = strings.ToLower(strings.TrimSpace(payload))
	code, isInvite := strings.CutPrefix(payload, invitePrefix)
	code, _, _ = strings.Cut(code, "_") // Після коду може стояти монета, рівні якої треба показати.
	if isInvite && inviteCodePattern.MatchString(code) {
		source = sourceFriend
		err := db.QueryRowContext(ctx, `SELECT chat_id FROM invite_links WHERE code = $1 AND chat_id <> $2`, code, chatID).Scan(&invitedBy)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return startOrigin{}, err
		}
	} else if sourcePattern.MatchString(payload) {
		source = payload
	}
	result, err := db.ExecContext(ctx, `INSERT INTO chat_sources (chat_id, source, invited_by) VALUES ($1, $2, $3)
		ON CONFLICT (chat_id) DO NOTHING`, chatID, source, invitedBy)
	if err != nil {
		return startOrigin{}, err
	}
	inserted, err := result.RowsAffected()
	return startOrigin{first: inserted > 0, gifted: inserted > 0 && invitedBy.Valid, tooLate: inserted == 0 && source == sourceFriend}, err
}

// noteFirstAlert завершує запрошення: друг поставив перший алерт, тому місця отримує й той, хто запросив.
func (a *App) noteFirstAlert(ctx context.Context, db databaseExecutor, chatID int64) error {
	if chatID <= 0 {
		return nil
	}
	var invitedBy sql.NullInt64
	err := db.QueryRowContext(ctx, `UPDATE chat_sources SET first_alert_at = NOW()
		WHERE chat_id = $1 AND first_alert_at IS NULL RETURNING invited_by`, chatID).Scan(&invitedBy)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !invitedBy.Valid) {
		return nil
	}
	if err != nil {
		return err
	}
	stats, err := loadInviteStats(ctx, db, invitedBy.Int64)
	if err != nil {
		return err
	}
	// Після максимуму нових місць немає, тож і писати нема про що.
	if before := (inviteStats{stats.received, stats.friends - 1}); before.places() == stats.places() {
		return nil
	}
	lang := a.getLangWithDB(ctx, db, invitedBy.Int64)
	a.sendScreen(ctx, invitedBy.Int64, screen{
		text:     "*" + apptelegram.InviteText(lang, "earned") + "*\n" + fmt.Sprintf(apptelegram.InviteText(lang, "earned_note"), giftPlaces, stats.places()),
		keyboard: apptelegram.InviteEarnedKeyboard(lang),
	})
	return nil
}

// inviteCode створює код один раз: старі посилання працюють завжди.
func inviteCode(ctx context.Context, db databaseExecutor, chatID int64) (string, error) {
	random := make([]byte, 7)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	code := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(random))[:10]
	if _, err := db.ExecContext(ctx, `INSERT INTO invite_links (chat_id, code) VALUES ($1, $2)
		ON CONFLICT (chat_id) DO NOTHING`, chatID, code); err != nil {
		return "", err
	}
	err := db.QueryRowContext(ctx, `SELECT code FROM invite_links WHERE chat_id = $1`, chatID).Scan(&code)
	return code, err
}

func (a *App) startLink(payload string) string {
	return "https://t.me/" + a.bot.Self.UserName + "?start=" + payload
}

func (a *App) inviteScreen(ctx context.Context, db databaseExecutor, chatID int64, lang string) (screen, error) {
	if chatID < 0 {
		return screen{text: apptelegram.InviteText(lang, "private_only"), keyboard: apptelegram.AlertListKeyboard(lang)}, nil
	}
	stats, err := loadInviteStats(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	code, err := inviteCode(ctx, db, chatID)
	if err != nil {
		return screen{}, err
	}
	link := a.startLink(invitePrefix + code)
	places := stats.places()
	mine, reward := cards.Slots{Have: places, Added: giftPlaces}, fmt.Sprintf(apptelegram.InviteText(lang, "reward"), giftPlaces)
	if places == maxPlaces {
		mine.Added, reward = 0, fmt.Sprintf(apptelegram.InviteText(lang, "reward_max"), maxPlaces)
	}
	text := strings.Join([]string{
		"*" + fmt.Sprintf(apptelegram.InviteText(lang, "title"), giftPlaces) + "*",
		reward, "",
		fmt.Sprintf(apptelegram.InviteText(lang, "stats"), stats.friends, places, maxPlaces),
		apptelegram.InviteText(lang, "link"),
		"`" + link + "`",
	}, "\n")
	return screen{
		text: text, keyboard: apptelegram.InviteKeyboard(lang, link),
		card: a.newCard(cards.Card{
			Kind: cards.Invite, Lang: lang, Slots: []cards.Slots{mine, {Have: basePlaces, Added: giftPlaces}},
		}, ""),
		ownMessage: true,
	}, nil
}

// startCommandScreen — перший екран. Мітка на кшталт site_eth одразу відкриває рівні цієї монети.
// Новій людині бот відповідає мовою її Telegram (own) і запам'ятовує цю мову: алерти приходять пізніше, без запиту.
func (a *App) startCommandScreen(ctx context.Context, db databaseExecutor, chatID int64, lang, own, payload string) (screen, error) {
	origin, err := a.recordStart(ctx, db, chatID, payload)
	if err != nil {
		return screen{}, err
	}
	if origin.first && own != lang {
		if err := ensureChatSettings(ctx, db, chatID, own); err != nil {
			return screen{}, err
		}
		lang = a.getLangWithDB(ctx, db, chatID) // Мову, вибрану раніше, це не змінює.
	}
	now := time.Now().UTC()
	if !a.priceAlertsEnabled {
		return a.startScreen(chatID, lang, now), nil
	}
	reply := a.startScreen(chatID, lang, now)
	label := payload[strings.LastIndexAny(payload, "_-")+1:]
	if symbol, ok := alertSymbol(label); ok && symbol != startCoin+"USDT" {
		reply = a.alertLevelsScreen(chatID, lang, symbol, "", now)
	}
	heading := ""
	switch {
	case origin.gifted:
		heading = "*" + fmt.Sprintf(apptelegram.InviteText(lang, "gifted"), giftPlaces) + "*\n" +
			fmt.Sprintf(apptelegram.InviteText(lang, "gifted_note"), basePlaces+giftPlaces, basePlaces) + "\n\n"
	case origin.tooLate:
		heading = apptelegram.InviteText(lang, "too_late") + "\n\n"
	}
	reply.text = heading + reply.text
	if reply.card != nil && reply.card.Caption != "" {
		reply.card.Caption = heading + reply.card.Caption
	}
	return reply, nil
}

func (a *App) handleInviteCallback(ctx context.Context, db databaseExecutor, query *tgbotapi.CallbackQuery, lang string) error {
	reply, err := a.inviteScreen(ctx, db, query.Message.Chat.ID, lang)
	if err != nil {
		return err
	}
	a.acknowledgeCallback(ctx, query.ID)
	a.replaceScreen(ctx, query.Message, reply)
	return nil
}
