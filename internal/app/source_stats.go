package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	defaultStatsDays = 30
	// maxStatsRows — решту міток складаємо в один рядок, щоб звіт вмістився в одне повідомлення.
	maxStatsRows = 20
)

// sourceStats — шлях людей з однієї мітки: відкрили бота, поставили алерт, користуються зараз.
type sourceStats struct {
	source                 string
	opened, alerted, using int
}

func (s *sourceStats) add(other sourceStats) {
	s.opened, s.alerted, s.using = s.opened+other.opened, s.alerted+other.alerted, s.using+other.using
}

// loadSourceStats рахує людей, які прийшли за останні days днів; 0 — за весь час.
func loadSourceStats(ctx context.Context, db databaseExecutor, days int) ([]sourceStats, error) {
	rows, err := db.QueryContext(ctx, `SELECT cs.source, COUNT(*), COUNT(cs.first_alert_at), COUNT(*) FILTER (WHERE
			EXISTS (SELECT 1 FROM price_alerts AS pa WHERE pa.chat_id = cs.chat_id AND pa.status = 'active')
			OR EXISTS (SELECT 1 FROM subscribers AS s WHERE s.chat_id = cs.chat_id AND s.is_subscribed))
		FROM chat_sources AS cs
		WHERE cs.source IS NOT NULL AND ($1::int = 0 OR cs.started_at >= NOW() - $1::int * INTERVAL '1 day')
		GROUP BY cs.source ORDER BY COUNT(*) DESC, cs.source`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []sourceStats
	for rows.Next() {
		var row sourceStats
		if err := rows.Scan(&row.source, &row.opened, &row.alerted, &row.using); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (a *App) isOwner(chatID int64) bool { return a.ownerChatID > 0 && chatID == a.ownerChatID }

func (a *App) statsScreen(ctx context.Context, db databaseExecutor, lang string, days int) (screen, error) {
	stats, err := loadSourceStats(ctx, db, days)
	if err != nil {
		return screen{}, err
	}
	var before int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_sources WHERE source IS NULL`).Scan(&before); err != nil {
		return screen{}, err
	}
	lines := []string{"*" + apptelegram.StatsText(lang, "title") + "*"}
	if len(stats) == 0 {
		lines = append(lines, apptelegram.StatsText(lang, "nobody"))
	} else {
		lines = append(lines, sourceTable(lang, stats)...)
	}
	lines = append(lines, fmt.Sprintf(apptelegram.StatsText(lang, "before"), before), "",
		apptelegram.StatsText(lang, "link"), "`"+a.startLink("ads1")+"`", apptelegram.StatsText(lang, "link_note"))
	return screen{text: strings.Join(lines, "\n"), keyboard: apptelegram.StatsKeyboard(lang, days)}, nil
}

func sourceTable(lang string, stats []sourceStats) []string {
	var total sourceStats
	for _, row := range stats {
		total.add(row)
	}
	if len(stats) > maxStatsRows {
		rest := sourceStats{source: apptelegram.StatsText(lang, "rest")}
		for _, row := range stats[maxStatsRows:] {
			rest.add(row)
		}
		stats = append(stats[:maxStatsRows:maxStatsRows], rest)
	}
	row := func(name, opened, alerted, using string) string {
		if letters := []rune(name); len(letters) > 14 {
			name = string(letters[:13]) + "…"
		}
		return fmt.Sprintf("%-14s%6s%7s%7s", name, opened, alerted, using)
	}
	numbers := func(s sourceStats) string {
		name := s.source
		if name == sourceDirect || name == sourceFriend {
			name = apptelegram.StatsText(lang, name)
		}
		return row(name, strconv.Itoa(s.opened), strconv.Itoa(s.alerted), strconv.Itoa(s.using))
	}
	summary := fmt.Sprintf(apptelegram.StatsText(lang, "summary"), total.opened, total.alerted,
		apptelegram.FormatDistance(float64(total.alerted)/float64(total.opened)*100))
	lines := []string{summary, "", "```", row(apptelegram.StatsText(lang, "source"),
		apptelegram.StatsText(lang, "opened"), apptelegram.StatsText(lang, "alerted"), apptelegram.StatsText(lang, "using"))}
	for _, source := range stats {
		lines = append(lines, numbers(source))
	}
	return append(lines, "```", apptelegram.StatsText(lang, "legend"))
}

func (a *App) handleStatsCallback(ctx context.Context, db databaseExecutor, query *tgbotapi.CallbackQuery, lang string) error {
	days, err := strconv.Atoi(strings.TrimPrefix(query.Data, apptelegram.StatsPrefix))
	if err != nil || !a.isOwner(query.Message.Chat.ID) || !apptelegram.AllowedStatsDays(days) {
		a.acknowledgeCallback(ctx, query.ID)
		return nil
	}
	reply, err := a.statsScreen(ctx, db, lang, days)
	if err != nil {
		return err
	}
	a.acknowledgeCallback(ctx, query.ID)
	a.replaceScreen(ctx, query.Message, reply)
	return nil
}
