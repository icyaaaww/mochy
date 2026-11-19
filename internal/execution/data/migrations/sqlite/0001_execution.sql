CREATE TABLE execution_executions (
	id             TEXT PRIMARY KEY,
	kind           TEXT NOT NULL,
	parent         TEXT,
	root           TEXT NOT NULL,
	owner          TEXT NOT NULL,
	branch         TEXT NOT NULL,
	root_run       TEXT NOT NULL,
	fence_key      TEXT NOT NULL,
	work_item      TEXT,
	delivery       TEXT NOT NULL,
	state          TEXT NOT NULL,
	cancel_reason  TEXT NOT NULL,
	outcome_status TEXT NOT NULL,
	failure_kind   TEXT NOT NULL,
	outcome_reason TEXT NOT NULL,
	result_inline  BLOB,
	result_ref     TEXT NOT NULL,
	ended_at       INTEGER,
	route          TEXT NOT NULL,
	handle         BLOB,
	version        INTEGER NOT NULL
);
CREATE INDEX execution_executions_owner ON execution_executions (owner);
CREATE INDEX execution_executions_parent ON execution_executions (parent);
CREATE UNIQUE INDEX execution_executions_work_item ON execution_executions (work_item) WHERE work_item IS NOT NULL;

CREATE TABLE execution_stream (
	key  TEXT NOT NULL,
	seq  INTEGER NOT NULL,
	type TEXT NOT NULL,
	ver  INTEGER NOT NULL,
	data BLOB,
	at   INTEGER NOT NULL,
	PRIMARY KEY (key, seq)
);
CREATE INDEX execution_stream_kind ON execution_stream (key, type, seq);

CREATE TABLE execution_stream_heads (
	key       TEXT PRIMARY KEY,
	head      INTEGER NOT NULL,
	fence_key TEXT NOT NULL
);

CREATE TABLE execution_pending (
	key  TEXT NOT NULL,
	seq  INTEGER NOT NULL,
	type TEXT NOT NULL,
	ver  INTEGER NOT NULL,
	data BLOB,
	at   INTEGER NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE execution_pending_heads (
	key       TEXT PRIMARY KEY,
	head      INTEGER NOT NULL,
	fence_key TEXT NOT NULL
);

CREATE TABLE execution_early_stops (
	owner   TEXT NOT NULL,
	exec_id TEXT NOT NULL,
	reason  TEXT NOT NULL,
	PRIMARY KEY (owner, exec_id)
);
