-- +goose Up
-- Кнопка ставить алерт на точну ціну, а «Про обидва» створює два алерти одним update.
-- Тому активний алерт унікальний за рівнем ціни, а не за відсотком від змінної бази.
UPDATE price_alerts AS duplicate SET status = 'canceled', updated_at = NOW()
WHERE duplicate.status = 'active' AND EXISTS (
    SELECT 1 FROM price_alerts AS kept
    WHERE kept.chat_id = duplicate.chat_id AND kept.symbol = duplicate.symbol
    AND kept.target_price = duplicate.target_price AND kept.status = 'active' AND kept.id < duplicate.id
);

CREATE UNIQUE INDEX price_alerts_one_active_target
    ON price_alerts (chat_id, symbol, target_price) WHERE status = 'active';
DROP INDEX price_alerts_one_active_threshold;

ALTER TABLE price_alerts
    ADD CONSTRAINT price_alerts_one_target_per_update UNIQUE (source_update_id, target_price),
    DROP CONSTRAINT price_alerts_source_update_id_key;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM price_alerts GROUP BY source_update_id HAVING COUNT(*) > 1)
       OR EXISTS (SELECT 1 FROM price_alerts WHERE status = 'active'
                  GROUP BY chat_id, symbol, change_percent HAVING COUNT(*) > 1) THEN
        RAISE EXCEPTION 'Cannot restore percentage uniqueness: alerts created from price buttons exist';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE price_alerts
    ADD CONSTRAINT price_alerts_source_update_id_key UNIQUE (source_update_id),
    DROP CONSTRAINT price_alerts_one_target_per_update;
CREATE UNIQUE INDEX price_alerts_one_active_threshold
    ON price_alerts (chat_id, symbol, change_percent) WHERE status = 'active';
DROP INDEX price_alerts_one_active_target;
