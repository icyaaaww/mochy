-- The run config a queued Turn's request resolved; a wake run starts with
-- the earliest pending Turn's. Empty for a TaskNotice.
ALTER TABLE inbox_items ADD COLUMN config bytea NOT NULL DEFAULT '\x';
CREATE INDEX inbox_items_claimed_by ON inbox_items (claimed_by, seq);
