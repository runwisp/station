-- secrets: write-only variables set in Station, as a JSON object of name to
-- sealed value (secretbox "v1:..." wire form). Names stay readable for the
-- dashboard; values never leave the station unsealed except in a dispatch.
-- NULL means none. On tasks they sit beside env and follow its override; on
-- runners they are merged under each task's env and secrets like runners.env.
-- toml_secret_names: the names (never values) of the runwisp.toml secrets a
-- runner sync reported for the task, as a JSON array. NULL means none.
-- +goose Up
ALTER TABLE tasks ADD COLUMN secrets TEXT;
ALTER TABLE tasks ADD COLUMN toml_secret_names TEXT;
ALTER TABLE runners ADD COLUMN secrets TEXT;

-- +goose Down
ALTER TABLE runners DROP COLUMN secrets;
ALTER TABLE tasks DROP COLUMN toml_secret_names;
ALTER TABLE tasks DROP COLUMN secrets;
