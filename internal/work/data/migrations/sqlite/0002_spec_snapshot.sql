-- The kind's policy as of enqueue (durations in microseconds; timeout and
-- retention 0 mean none and forever). purge_at = ended_at + retention, set
-- when the item ends with a retention. A keep_key item holds its
-- dedupe_key until it is purged; other items free it when they end.
ALTER TABLE work_items ADD COLUMN spec_max_attempts INTEGER NOT NULL DEFAULT 3;
ALTER TABLE work_items ADD COLUMN spec_backoff_base INTEGER NOT NULL DEFAULT 1000000;
ALTER TABLE work_items ADD COLUMN spec_backoff_cap INTEGER NOT NULL DEFAULT 300000000;
ALTER TABLE work_items ADD COLUMN spec_timeout INTEGER NOT NULL DEFAULT 0;
ALTER TABLE work_items ADD COLUMN spec_retention INTEGER NOT NULL DEFAULT 604800000000;
ALTER TABLE work_items ADD COLUMN spec_keep_key INTEGER NOT NULL DEFAULT 0;
ALTER TABLE work_items ADD COLUMN purge_at INTEGER;
UPDATE work_items SET purge_at = ended_at + 604800000000 WHERE ended_at IS NOT NULL;
DROP INDEX work_items_ended;
CREATE INDEX work_items_purge ON work_items (kind, purge_at);
DROP INDEX work_items_live_key;
CREATE UNIQUE INDEX work_items_key ON work_items (kind, dedupe_key)
	WHERE dedupe_key IS NOT NULL AND (state IN (1, 2, 3) OR spec_keep_key);
