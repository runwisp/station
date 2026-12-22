-- +goose Up

-- Orgs get their roles when they are created. Developers may edit check-ins
-- too, so those that are still as created gain that.
UPDATE roles SET permissions = '["*.read","tasks.*","runners.*","checkins.*"]',
    description = CASE description WHEN 'Sees everything; creates and edits tasks and runners'
        THEN 'Sees everything; creates and edits tasks, runners and check-ins' ELSE description END
WHERE name = 'Developer' AND permissions = '["*.read","tasks.*","runners.*"]';

-- +goose Down
UPDATE roles SET permissions = '["*.read","tasks.*","runners.*"]',
    description = CASE description WHEN 'Sees everything; creates and edits tasks, runners and check-ins'
        THEN 'Sees everything; creates and edits tasks and runners' ELSE description END
WHERE name = 'Developer' AND permissions = '["*.read","tasks.*","runners.*","checkins.*"]';
