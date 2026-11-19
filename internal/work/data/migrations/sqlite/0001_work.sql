-- state: 1 scheduled, 2 running, 3 parked, 4 succeeded, 5 dead, 6 cancelled.
-- seq is the AttemptNo; lease_gen the gen of the latest attempt. The
-- attempt columns (holder .. deadline) are set exactly while running.
-- lease_due mirrors the lease expiry by the DB clock while running.
CREATE TABLE work_items (
	id                TEXT PRIMARY KEY,
	kind              TEXT NOT NULL,
	dedupe_key        TEXT,
	fence_key         TEXT NOT NULL,
	payload           BLOB NOT NULL,
	state             INTEGER NOT NULL,
	due               INTEGER NOT NULL,
	rerun_at          INTEGER,
	wait_gen          INTEGER NOT NULL,
	cancel_requested  INTEGER NOT NULL,
	cancel_reason     TEXT NOT NULL,
	failures          INTEGER NOT NULL,
	seq               INTEGER NOT NULL,
	lease_gen         INTEGER NOT NULL,
	holder            TEXT,
	started_at        INTEGER,
	wait_gen_at_claim INTEGER NOT NULL,
	deadline          INTEGER,
	ended_at          INTEGER,
	lease_due         INTEGER,
	version           INTEGER NOT NULL
);
CREATE INDEX work_items_due ON work_items (state, kind, due);
CREATE INDEX work_items_lease_due ON work_items (state, lease_due);
CREATE INDEX work_items_fence ON work_items (fence_key);
CREATE INDEX work_items_ended ON work_items (kind, ended_at);
CREATE UNIQUE INDEX work_items_live_key ON work_items (kind, dedupe_key)
	WHERE state IN (1, 2, 3) AND dedupe_key IS NOT NULL;

-- The attempt log, one unfenced store log stream per item, seq = AttemptNo.
CREATE TABLE work_attempts (
	key  TEXT NOT NULL,
	seq  INTEGER NOT NULL,
	type TEXT NOT NULL,
	ver  INTEGER NOT NULL,
	data BLOB,
	at   INTEGER NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE work_attempts_heads (
	key       TEXT PRIMARY KEY,
	head      INTEGER NOT NULL,
	fence_key TEXT NOT NULL
);

-- One cursor per tailing kind, guarded by the lease "tail:"+kind.
CREATE TABLE work_tail_cursors (
	kind  TEXT PRIMARY KEY,
	epoch INTEGER NOT NULL,
	pos   INTEGER NOT NULL
);

CREATE TABLE work_tail_dead (
	kind  TEXT NOT NULL,
	epoch INTEGER NOT NULL,
	pos   INTEGER NOT NULL,
	cause TEXT NOT NULL,
	at    INTEGER NOT NULL,
	PRIMARY KEY (kind, epoch, pos)
);
