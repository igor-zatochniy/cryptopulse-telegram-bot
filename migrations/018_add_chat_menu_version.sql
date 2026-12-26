-- +goose Up
-- menu_version — яке меню команд чат уже отримав: мова та склад. Попередня версія коду колонку не читає.
ALTER TABLE subscribers ADD COLUMN menu_version TEXT;

-- +goose Down
ALTER TABLE subscribers DROP COLUMN menu_version;
