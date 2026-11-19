-- When a paired machine was created and its daemon last connected; NULL for
-- the desktop's own host and rows written before they were kept.
ALTER TABLE machine_machines ADD COLUMN created_at INTEGER;
ALTER TABLE machine_machines ADD COLUMN last_seen_at INTEGER;

-- A deferred order (a stop no caller could deliver) waits for its machine's
-- next connection instead of failing while it is offline.
ALTER TABLE machine_calls ADD COLUMN durable INTEGER NOT NULL DEFAULT 0;

-- Open pairings. A row is deleted when its daemon confirms (the machine is
-- created in the same transaction) and expired rows are deleted by the next
-- start; code is unique among the rows left. Only the link token's digest
-- is kept.
CREATE TABLE machine_pairings (
	id           TEXT PRIMARY KEY,
	code         TEXT NOT NULL UNIQUE,
	token_digest BLOB NOT NULL UNIQUE,
	public_key   BLOB NOT NULL,
	fingerprint  TEXT NOT NULL,
	meta         TEXT NOT NULL,
	state        INTEGER NOT NULL,
	expires_at   INTEGER NOT NULL,
	owner        TEXT NOT NULL,
	approver     TEXT NOT NULL,
	name         TEXT NOT NULL,
	via          TEXT NOT NULL,
	version      INTEGER NOT NULL
);
CREATE INDEX machine_pairings_expires ON machine_pairings (expires_at);

-- One row per serialized scope: an owner's machine count, the pairing
-- table's bound. A writer locks its row before it counts.
CREATE TABLE machine_locks (
	name TEXT PRIMARY KEY
);
