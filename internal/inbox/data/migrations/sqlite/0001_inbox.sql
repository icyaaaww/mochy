CREATE TABLE inbox_items (
	seq        INTEGER PRIMARY KEY AUTOINCREMENT,
	id         TEXT NOT NULL UNIQUE,
	owner      TEXT NOT NULL,
	branch     TEXT NOT NULL,
	kind       TEXT NOT NULL,
	mode       TEXT NOT NULL,
	content    TEXT NOT NULL,
	idem_key   TEXT NOT NULL,
	state      TEXT NOT NULL,
	claimed_by TEXT NOT NULL,
	queued_at  INTEGER NOT NULL,
	ended_at   INTEGER,
	version    INTEGER NOT NULL
);
CREATE UNIQUE INDEX inbox_items_owner_key ON inbox_items (owner, idem_key);
CREATE INDEX inbox_items_branch_state ON inbox_items (branch, state, seq);
CREATE INDEX inbox_items_ended ON inbox_items (ended_at);

CREATE TABLE inbox_questions (
	id           TEXT PRIMARY KEY,
	owner        TEXT NOT NULL,
	branch       TEXT NOT NULL,
	root_branch  TEXT NOT NULL,
	run_id       TEXT NOT NULL,
	root_run     TEXT NOT NULL,
	tool_call_id TEXT NOT NULL,
	kind         TEXT NOT NULL,
	subject      TEXT NOT NULL,
	intent       TEXT NOT NULL,
	away_timeout INTEGER NOT NULL,
	asked_at     INTEGER NOT NULL,
	deadline     INTEGER NOT NULL,
	outcome_kind TEXT NOT NULL,
	outcome      TEXT,
	ended_at     INTEGER,
	version      INTEGER NOT NULL
);
CREATE UNIQUE INDEX inbox_questions_call ON inbox_questions (run_id, tool_call_id);
CREATE INDEX inbox_questions_branch ON inbox_questions (branch);
CREATE INDEX inbox_questions_root_branch ON inbox_questions (root_branch);
CREATE INDEX inbox_questions_owner_root ON inbox_questions (owner, root_run);
CREATE INDEX inbox_questions_subject ON inbox_questions (owner, branch, subject);
CREATE INDEX inbox_questions_ended ON inbox_questions (ended_at);

CREATE TABLE inbox_presence (
	owner      TEXT NOT NULL,
	root_run   TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	PRIMARY KEY (owner, root_run)
);
