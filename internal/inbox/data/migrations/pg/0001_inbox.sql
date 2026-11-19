CREATE TABLE inbox_items (
	seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id         text NOT NULL UNIQUE,
	owner      text NOT NULL,
	branch     text NOT NULL,
	kind       text NOT NULL,
	mode       text NOT NULL,
	content    text NOT NULL,
	idem_key   text NOT NULL,
	state      text NOT NULL,
	claimed_by text NOT NULL,
	queued_at  timestamptz NOT NULL,
	ended_at   timestamptz,
	version    bigint NOT NULL
);
CREATE UNIQUE INDEX inbox_items_owner_key ON inbox_items (owner, idem_key);
CREATE INDEX inbox_items_branch_state ON inbox_items (branch, state, seq);
CREATE INDEX inbox_items_ended ON inbox_items (ended_at);

CREATE TABLE inbox_questions (
	id           text PRIMARY KEY,
	owner        text NOT NULL,
	branch       text NOT NULL,
	root_branch  text NOT NULL,
	run_id       text NOT NULL,
	root_run     text NOT NULL,
	tool_call_id text NOT NULL,
	kind         text NOT NULL,
	subject      text NOT NULL,
	intent       text NOT NULL,
	away_timeout bigint NOT NULL,
	asked_at     timestamptz NOT NULL,
	deadline     timestamptz NOT NULL,
	outcome_kind text NOT NULL,
	outcome      text,
	ended_at     timestamptz,
	version      bigint NOT NULL
);
CREATE UNIQUE INDEX inbox_questions_call ON inbox_questions (run_id, tool_call_id);
CREATE INDEX inbox_questions_branch ON inbox_questions (branch);
CREATE INDEX inbox_questions_root_branch ON inbox_questions (root_branch);
CREATE INDEX inbox_questions_owner_root ON inbox_questions (owner, root_run);
CREATE INDEX inbox_questions_subject ON inbox_questions (owner, branch, subject);
CREATE INDEX inbox_questions_ended ON inbox_questions (ended_at);

CREATE TABLE inbox_presence (
	owner      text NOT NULL,
	root_run   text NOT NULL,
	expires_at timestamptz NOT NULL,
	PRIMARY KEY (owner, root_run)
);
