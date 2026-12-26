-- +goose Up
-- digest_minute — хвилина доби за Києвом для зведення раз на день; NULL означає розсилку за interval_minutes.
-- Попередня версія коду читає лише interval_minutes, тому для зведення там стоїть 1440.
ALTER TABLE subscribers
    ADD COLUMN digest_minute SMALLINT CHECK (digest_minute BETWEEN 0 AND 1439);
-- Зведення лишається kind = 'scheduled': воно так само скасовується відпискою і не дублюється в чаті.
ALTER TABLE notification_jobs ADD COLUMN digest BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE notification_jobs DROP COLUMN digest;
ALTER TABLE subscribers DROP COLUMN digest_minute;
