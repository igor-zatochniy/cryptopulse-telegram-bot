-- +goose Up
-- telegram_message_id — повідомлення, у якому алерт дійшов до чату: наступні рівні, що спрацюють за кілька хвилин,
-- збираються в одне повідомлення замість нього. photo_file_id — картка, яку людина може переслати другові.
ALTER TABLE notification_jobs
    ADD COLUMN telegram_message_id BIGINT,
    ADD COLUMN photo_file_id TEXT;

-- +goose Down
ALTER TABLE notification_jobs
    DROP COLUMN telegram_message_id,
    DROP COLUMN photo_file_id;
