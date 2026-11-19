-- state: 1 scheduled, 2 running, 3 parked, 4 succeeded, 5 dead, 6 cancelled.
-- seq is the AttemptNo; lease_gen the gen of the latest attempt. The
-- attempt columns (holder .. deadline) are set exactly while running.
-- lease_due mirrors the lease expiry by the DB clock while running.
CREATE TABLE work_items (
	id                text PRIMARY KEY,
	kind              text NOT NULL,
	dedupe_key        text,
	fence_key         text NOT NULL,
	payload           bytea NOT NULL,
	state             integer NOT NULL,
	due               timestamptz NOT NULL,
	rerun_at          timestamptz,
	wait_gen          bigint NOT NULL,
	cancel_requested  boolean NOT NULL,
	cancel_reason     text NOT NULL,
	failures          bigint NOT NULL,
	seq               bigint NOT NULL,
	lease_gen         bigint NOT NULL,
	holder            text,
	started_at        timestamptz,
	wait_gen_at_claim bigint NOT NULL,
	deadline          timestamptz,
	ended_at          timestamptz,
	lease_due         timestamptz,
	version           bigint NOT NULL
);
CREATE INDEX work_items_due ON work_items (state, kind, due);
CREATE INDEX work_items_lease_due ON work_items (state, lease_due);
CREATE INDEX work_items_fence ON work_items (fence_key);
CREATE INDEX work_items_ended ON work_items (kind, ended_at);
CREATE UNIQUE INDEX work_items_live_key ON work_items (kind, dedupe_key)
	WHERE state IN (1, 2, 3) AND dedupe_key IS NOT NULL;

-- The attempt log, one unfenced store log stream per item, seq = AttemptNo.
CREATE TABLE work_attempts (
	key  text NOT NULL,
	seq  bigint NOT NULL,
	type text NOT NULL,
	ver  integer NOT NULL,
	data bytea,
	at   timestamptz NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE work_attempts_heads (
	key       text PRIMARY KEY,
	head      bigint NOT NULL,
	fence_key text NOT NULL
);

-- One cursor per tailing kind, guarded by the lease "tail:"+kind.
CREATE TABLE work_tail_cursors (
	kind  text PRIMARY KEY,
	epoch bigint NOT NULL,
	pos   bigint NOT NULL
);

CREATE TABLE work_tail_dead (
	kind  text NOT NULL,
	epoch bigint NOT NULL,
	pos   bigint NOT NULL,
	cause text NOT NULL,
	at    timestamptz NOT NULL,
	PRIMARY KEY (kind, epoch, pos)
);
