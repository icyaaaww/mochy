-- When a paired machine was created and its daemon last connected; NULL for
-- the desktop's own host and rows written before they were kept.
ALTER TABLE machine_machines ADD COLUMN created_at timestamptz;
ALTER TABLE machine_machines ADD COLUMN last_seen_at timestamptz;

-- A deferred order (a stop no caller could deliver) waits for its machine's
-- next connection instead of failing while it is offline.
ALTER TABLE machine_calls ADD COLUMN durable boolean NOT NULL DEFAULT false;

-- Open pairings. A row is deleted when its daemon confirms (the machine is
-- created in the same transaction) and expired rows are deleted by the next
-- start; code is unique among the rows left. Only the link token's digest
-- is kept.
CREATE TABLE machine_pairings (
	id           text PRIMARY KEY,
	code         text NOT NULL UNIQUE,
	token_digest bytea NOT NULL UNIQUE,
	public_key   bytea NOT NULL,
	fingerprint  text NOT NULL,
	meta         text NOT NULL,
	state        integer NOT NULL,
	expires_at   timestamptz NOT NULL,
	owner        text NOT NULL,
	approver     text NOT NULL,
	name         text NOT NULL,
	via          text NOT NULL,
	version      bigint NOT NULL
);
CREATE INDEX machine_pairings_expires ON machine_pairings (expires_at);

-- One row per serialized scope: an owner's machine count, the pairing
-- table's bound. A writer locks its row before it counts.
CREATE TABLE machine_locks (
	name text PRIMARY KEY
);
