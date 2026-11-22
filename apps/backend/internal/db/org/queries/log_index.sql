-- name: ListPendingLogIndexEntries :many
-- Runs whose sketch is still to be built (AttachExecutionLogArchive inserts
-- their rows): the indexer re-queues them at boot and after its queue
-- overflowed.
SELECT execution_id FROM log_index_entries
WHERE org_id = $1 AND shard_id IS NULL AND staged IS NULL
ORDER BY execution_id
LIMIT $2;

-- name: GetPendingLogIndexEntry :one
-- What a pending run's index entry records about it. started_at falls back
-- to created_at and finished_at to updated_at for a run that never reported
-- them.
SELECT x.task_id, x.runner_id,
       COALESCE(x.started_at, x.created_at)::bigint AS started_at,
       COALESCE(x.finished_at, x.updated_at)::bigint AS finished_at,
       COALESCE(x.log_path, '')::text AS log_path
FROM log_index_entries e
JOIN executions x ON x.org_id = e.org_id AND x.id = e.execution_id
WHERE e.org_id = $1 AND e.execution_id = $2 AND e.shard_id IS NULL AND e.staged IS NULL;

-- name: StageLogIndexEntry :execrows
-- Guarded on the row still being pending, so a duplicate build stages once.
UPDATE log_index_entries SET staged = $3, bucket_day = $4
WHERE org_id = $1 AND execution_id = $2 AND shard_id IS NULL AND staged IS NULL;

-- name: DeleteLogIndexEntry :exec
-- A run that won't be indexed (its org isn't, or its archive is unreadable).
DELETE FROM log_index_entries WHERE org_id = $1 AND execution_id = $2;

-- name: CountStagedLogIndexDays :many
SELECT bucket_day::date AS bucket_day, count(*)::bigint AS staged
FROM log_index_entries
WHERE org_id = $1 AND shard_id IS NULL AND staged IS NOT NULL
GROUP BY bucket_day
ORDER BY bucket_day;

-- name: ListStagedLogIndexEntries :many
SELECT execution_id, staged FROM log_index_entries
WHERE org_id = $1 AND bucket_day = $2 AND shard_id IS NULL AND staged IS NOT NULL
ORDER BY execution_id
LIMIT $3;

-- name: InsertLogIndexShard :exec
INSERT INTO log_index_shards (org_id, id, bucket_day, key, entries, bytes)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: MoveLogIndexEntriesToShard :execrows
-- Packs unpacked entries (staged, or a pending run whose entry is too big to
-- stage) into a shard. Guarded on them still being unpacked: the caller
-- compares the count with what it packed, to tell a lost claim.
UPDATE log_index_entries SET shard_id = sqlc.arg(shard_id)::text, staged = NULL, bucket_day = sqlc.arg(bucket_day)::date
WHERE org_id = sqlc.arg(org_id) AND execution_id IN (SELECT jsonb_array_elements_text(sqlc.arg(execution_ids_json)::text::jsonb)) AND shard_id IS NULL;

-- name: ListLogIndexDaysToMerge :many
-- Finished days (before $2) stored as more than one shard.
SELECT bucket_day::date AS bucket_day FROM log_index_shards
WHERE org_id = $1 AND bucket_day < $2
GROUP BY bucket_day
HAVING count(*) > 1;

-- name: ListLogIndexShardsOfDay :many
SELECT * FROM log_index_shards WHERE org_id = $1 AND bucket_day = $2 ORDER BY id;

-- name: ListLogIndexShardsToRepack :many
-- Shards whose live entries (the rows still naming them) are down to three
-- quarters of what their blob holds, or fewer.
SELECT s.* FROM log_index_shards s
WHERE s.org_id = $1
  AND (SELECT count(*) FROM log_index_entries e WHERE e.org_id = s.org_id AND e.shard_id = s.id) * 4 <= s.entries * 3
ORDER BY s.id;

-- name: ListLiveLogIndexEntries :many
SELECT execution_id FROM log_index_entries
WHERE org_id = sqlc.arg(org_id) AND shard_id IN (SELECT jsonb_array_elements_text(sqlc.arg(shard_ids_json)::text::jsonb));

-- name: DeleteLogIndexShards :execrows
DELETE FROM log_index_shards WHERE org_id = sqlc.arg(org_id) AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb));

-- name: RepointLogIndexEntries :exec
UPDATE log_index_entries SET shard_id = sqlc.arg(new_shard_id)::text
WHERE org_id = sqlc.arg(org_id) AND shard_id IN (SELECT jsonb_array_elements_text(sqlc.arg(old_shard_ids_json)::text::jsonb));

-- name: ListLogIndexShardsInRange :many
-- Search: the shards of the runs that ended from one UTC day through another.
SELECT * FROM log_index_shards
WHERE org_id = $1 AND bucket_day BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
ORDER BY bucket_day DESC, id;

-- name: ListStagedLogIndexInRange :many
-- Search: the staged entries of the same days, at most a day's worth or so
-- (they are packed at 1024 a day and once their day is over). Each names its
-- task, which the search filters on, so no run row is read.
SELECT staged FROM log_index_entries
WHERE org_id = $1 AND shard_id IS NULL AND staged IS NOT NULL
  AND bucket_day BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date;
