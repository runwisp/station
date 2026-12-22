-- +goose Up

-- When the station holding the lease was last alive, and the last time it was
-- down: from its last renewal to the next one, when they are too far apart
-- (a stop, a crash, a suspended machine). A check-in that was due then isn't
-- recorded as missed.
ALTER TABLE instance_lease
    ADD COLUMN seen_at BIGINT,
    ADD COLUMN down_from BIGINT,
    ADD COLUMN down_until BIGINT;

-- +goose Down
ALTER TABLE instance_lease
    DROP COLUMN down_until,
    DROP COLUMN down_from,
    DROP COLUMN seen_at;
