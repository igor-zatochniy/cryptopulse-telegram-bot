-- +goose Up
-- Звідки вперше прийшла людина. source — мітка з посилання t.me/<bot>?start=<мітка>: 'direct' без мітки,
-- 'friend' за запрошенням, NULL для чатів, які користувалися ботом до появи обліку.
CREATE TABLE chat_sources (
    chat_id BIGINT PRIMARY KEY CHECK (chat_id > 0),
    source TEXT CHECK (source ~ '^[a-z0-9_-]{1,32}$'),
    invited_by BIGINT CHECK (invited_by <> chat_id),
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    first_alert_at TIMESTAMPTZ
);
CREATE INDEX chat_sources_invited_by ON chat_sources (invited_by) WHERE invited_by IS NOT NULL;
CREATE INDEX chat_sources_started_at ON chat_sources (started_at);

-- Код замість Telegram ID: посилання не розкриває, хто саме запросив.
CREATE TABLE invite_links (
    chat_id BIGINT PRIMARY KEY CHECK (chat_id > 0),
    code TEXT NOT NULL UNIQUE CHECK (code ~ '^[a-z2-7]{10}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Наявні користувачі не новачки: вони не дають подарунок за запрошенням і не потрапляють у звіт як нові.
INSERT INTO chat_sources (chat_id, started_at, first_alert_at)
SELECT known.chat_id, MIN(known.seen_at), MIN(known.alert_at)
FROM (
    SELECT chat_id, NOW() AS seen_at, NULL::timestamptz AS alert_at FROM subscribers
    UNION ALL SELECT chat_id, created_at, created_at FROM price_alerts
    UNION ALL SELECT chat_id, created_at, NULL FROM telegram_updates
) AS known
WHERE known.chat_id > 0 GROUP BY known.chat_id;

-- +goose Down
DROP TABLE invite_links;
DROP TABLE chat_sources;
