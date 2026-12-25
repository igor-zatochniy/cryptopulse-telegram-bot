-- +goose Up
-- card містить дані для малювання картки. message_text лишається повним текстом:
-- його надсилає попередня версія коду, а нова — якщо картку не вдалося намалювати або надіслати.
ALTER TABLE telegram_replies
    ADD COLUMN card JSONB,
    ADD COLUMN photo_message BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE notification_jobs ADD COLUMN card JSONB;

-- +goose Down
ALTER TABLE notification_jobs DROP COLUMN card;
ALTER TABLE telegram_replies DROP COLUMN photo_message, DROP COLUMN card;
