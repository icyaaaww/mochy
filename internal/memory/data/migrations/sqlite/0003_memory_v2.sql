-- Additive Memory v2 lightweight state tables (zero markdown bodies, zero
-- pseudo-URIs). Legacy pipeline tables from 0002_memory_pipeline.sql remain
-- untouched so the previous binary can roll back cleanly.

CREATE TABLE memory_cursors (
	owner                   TEXT NOT NULL,
	scope_id                TEXT NOT NULL,
	branch_id               TEXT NOT NULL,
	inherited_parent_branch TEXT NOT NULL DEFAULT '',
	inherited_up_to_seq     INTEGER NOT NULL DEFAULT 0,
	branch_up_to_seq        INTEGER NOT NULL DEFAULT 0,
	last_run_model          TEXT NOT NULL DEFAULT '',
	due_at                  INTEGER,
	tainted                 INTEGER NOT NULL DEFAULT 0,
	closed                  INTEGER NOT NULL DEFAULT 0,
	reset_epoch             INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (owner, scope_id, branch_id)
);
CREATE INDEX memory_cursors_due ON memory_cursors (owner, scope_id, due_at)
	WHERE due_at IS NOT NULL AND closed = 0 AND tainted = 0;

CREATE TABLE memory_card_stats (
	owner            TEXT NOT NULL,
	scope_id         TEXT NOT NULL,
	rel_path         TEXT NOT NULL,
	read_count       INTEGER NOT NULL DEFAULT 0,
	cited_count      INTEGER NOT NULL DEFAULT 0,
	frontpage_hidden INTEGER NOT NULL DEFAULT 0,
	last_used_at     INTEGER,
	created_at       INTEGER NOT NULL,
	PRIMARY KEY (owner, scope_id, rel_path)
);

CREATE TABLE memory_card_read_dedup (
	owner       TEXT NOT NULL,
	scope_id    TEXT NOT NULL,
	run_id      TEXT NOT NULL,
	call_id     TEXT NOT NULL,
	rel_path    TEXT NOT NULL,
	recorded_at INTEGER NOT NULL,
	PRIMARY KEY (owner, scope_id, run_id, call_id)
);
CREATE INDEX memory_card_read_dedup_recorded ON memory_card_read_dedup (owner, scope_id, recorded_at);

CREATE TABLE memory_state (
	owner                         TEXT NOT NULL,
	scope_id                      TEXT NOT NULL,
	enabled_at                    INTEGER,
	reset_epoch                   INTEGER NOT NULL DEFAULT 0,
	active_run_id                 TEXT NOT NULL DEFAULT '',
	active_branch                 TEXT NOT NULL DEFAULT '',
	active_to_seq                 INTEGER NOT NULL DEFAULT 0,
	last_tool_model               TEXT NOT NULL DEFAULT '',
	last_tokens_json              TEXT NOT NULL DEFAULT '{}',
	last_generated_summaries_json TEXT NOT NULL DEFAULT '{}',
	backoff_until                 INTEGER,
	fail_count                    INTEGER NOT NULL DEFAULT 0,
	last_run_at                   INTEGER,
	PRIMARY KEY (owner, scope_id)
);

CREATE TABLE memory_vectors (
	owner         TEXT NOT NULL,
	scope_id      TEXT NOT NULL,
	rel_path      TEXT NOT NULL,
	content_token TEXT NOT NULL,
	section       TEXT NOT NULL DEFAULT '',
	embedding     BLOB NOT NULL,
	PRIMARY KEY (owner, scope_id, rel_path)
);
CREATE INDEX memory_vectors_scope_section ON memory_vectors (owner, scope_id, section);

-- Legacy items already migrated into the memory root, by the card id they
-- became, so a migrated card the owner deleted is not migrated again.
CREATE TABLE memory_migrated (
	owner       TEXT NOT NULL,
	scope_id    TEXT NOT NULL,
	source_key  TEXT NOT NULL,
	migrated_at INTEGER NOT NULL,
	PRIMARY KEY (owner, scope_id, source_key)
);
