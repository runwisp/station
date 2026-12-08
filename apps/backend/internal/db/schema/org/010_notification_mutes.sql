-- notification_mutes: a task or runner whose notifications are off. While
-- its row exists, nothing about it (a runner's: nothing about its tasks
-- either) is sent or added to the inbox, whatever the rules say.
-- target_kind is 'task' or 'runner'. A row outliving its task or runner is
-- harmless: nothing is raised about an ID that is gone.
-- +goose Up
CREATE TABLE notification_mutes (
    org_id      TEXT NOT NULL,
    target_kind TEXT NOT NULL,
    target_id   TEXT NOT NULL,
    created_at  BIGINT NOT NULL,
    PRIMARY KEY (org_id, target_kind, target_id)
);

-- +goose Down
DROP TABLE notification_mutes;
