CREATE TABLE execution_executions (
	id             text PRIMARY KEY,
	kind           text NOT NULL,
	parent         text,
	root           text NOT NULL,
	owner          text NOT NULL,
	branch         text NOT NULL,
	root_run       text NOT NULL,
	fence_key      text NOT NULL,
	work_item      text,
	delivery       text NOT NULL,
	state          text NOT NULL,
	cancel_reason  text NOT NULL,
	outcome_status text NOT NULL,
	failure_kind   text NOT NULL,
	outcome_reason text NOT NULL,
	result_inline  bytea,
	result_ref     text NOT NULL,
	ended_at       timestamptz,
	route          text NOT NULL,
	handle         bytea,
	version        bigint NOT NULL
);
CREATE INDEX execution_executions_owner ON execution_executions (owner);
CREATE INDEX execution_executions_parent ON execution_executions (parent);
CREATE UNIQUE INDEX execution_executions_work_item ON execution_executions (work_item) WHERE work_item IS NOT NULL;

CREATE TABLE execution_stream (
	key  text NOT NULL,
	seq  bigint NOT NULL,
	type text NOT NULL,
	ver  integer NOT NULL,
	data bytea,
	at   timestamptz NOT NULL,
	PRIMARY KEY (key, seq)
);
CREATE INDEX execution_stream_kind ON execution_stream (key, type, seq);

CREATE TABLE execution_stream_heads (
	key       text PRIMARY KEY,
	head      bigint NOT NULL,
	fence_key text NOT NULL
);

CREATE TABLE execution_pending (
	key  text NOT NULL,
	seq  bigint NOT NULL,
	type text NOT NULL,
	ver  integer NOT NULL,
	data bytea,
	at   timestamptz NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE execution_pending_heads (
	key       text PRIMARY KEY,
	head      bigint NOT NULL,
	fence_key text NOT NULL
);

CREATE TABLE execution_early_stops (
	owner   text NOT NULL,
	exec_id text NOT NULL,
	reason  text NOT NULL,
	PRIMARY KEY (owner, exec_id)
);
