-- The hash of the client request that queued a Turn; a retry under the
-- same key with another hash is a conflict.
ALTER TABLE inbox_items ADD COLUMN request_hash bytea NOT NULL DEFAULT '\x';
