-- +goose Up
-- quiet_nights — повідомлення вночі надходять без звуку. Попередня версія коду колонку не читає.
ALTER TABLE subscribers ADD COLUMN quiet_nights BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE telegram_mutation_versions
    DROP CONSTRAINT telegram_mutation_versions_setting_check,
    ADD CONSTRAINT telegram_mutation_versions_setting_check
        CHECK (setting IN ('subscription', 'interval', 'language', 'quiet_nights'));

-- +goose Down
DELETE FROM telegram_mutation_versions WHERE setting = 'quiet_nights';
ALTER TABLE telegram_mutation_versions
    DROP CONSTRAINT telegram_mutation_versions_setting_check,
    ADD CONSTRAINT telegram_mutation_versions_setting_check
        CHECK (setting IN ('subscription', 'interval', 'language'));
ALTER TABLE subscribers DROP COLUMN quiet_nights;
