-- Additive Memory v2 lightweight state tables (zero markdown bodies, zero
-- pseudo-URIs). Legacy pipeline tables from 0002_memory_pipeline.sql remain
-- untouched so the previous binary can roll back cleanly.

CREATE TABLE memory_cursors (
	owner                   text NOT NULL,
	scope_id                text NOT NULL,
	branch_id               text NOT NULL,
	inherited_parent_branch text NOT NULL DEFAULT '',
	inherited_up_to_seq     bigint NOT NULL DEFAULT 0,
	branch_up_to_seq        bigint NOT NULL DEFAULT 0,
	last_run_model          text NOT NULL DEFAULT '',
	due_at                  timestamptz,
	tainted                 boolean NOT NULL DEFAULT false,
	closed                  boolean NOT NULL DEFAULT false,
	reset_epoch             bigint NOT NULL DEFAULT 0,
	PRIMARY KEY (owner, scope_id, branch_id)
);
CREATE INDEX memory_cursors_due ON memory_cursors (owner, scope_id, due_at)
	WHERE due_at IS NOT NULL AND NOT closed AND NOT tainted;

CREATE TABLE memory_card_stats (
	owner            text NOT NULL,
	scope_id         text NOT NULL,
	rel_path         text NOT NULL,
	read_count       bigint NOT NULL DEFAULT 0,
	cited_count      bigint NOT NULL DEFAULT 0,
	frontpage_hidden boolean NOT NULL DEFAULT false,
	last_used_at     timestamptz,
	created_at       timestamptz NOT NULL,
	PRIMARY KEY (owner, scope_id, rel_path)
);

CREATE TABLE memory_card_read_dedup (
	owner       text NOT NULL,
	scope_id    text NOT NULL,
	run_id      text NOT NULL,
	call_id     text NOT NULL,
	rel_path    text NOT NULL,
	recorded_at timestamptz NOT NULL,
	PRIMARY KEY (owner, scope_id, run_id, call_id)
);
CREATE INDEX memory_card_read_dedup_recorded ON memory_card_read_dedup (owner, scope_id, recorded_at);

CREATE TABLE memory_state (
	owner                         text NOT NULL,
	scope_id                      text NOT NULL,
	enabled_at                    timestamptz,
	reset_epoch                   bigint NOT NULL DEFAULT 0,
	active_run_id                 text NOT NULL DEFAULT '',
	active_branch                 text NOT NULL DEFAULT '',
	active_to_seq                 bigint NOT NULL DEFAULT 0,
	last_tool_model               text NOT NULL DEFAULT '',
	last_tokens_json              text NOT NULL DEFAULT '{}',
	last_generated_summaries_json text NOT NULL DEFAULT '{}',
	backoff_until                 timestamptz,
	fail_count                    bigint NOT NULL DEFAULT 0,
	last_run_at                   timestamptz,
	PRIMARY KEY (owner, scope_id)
);

CREATE TABLE memory_vectors (
	owner         text NOT NULL,
	scope_id      text NOT NULL,
	rel_path      text NOT NULL,
	content_token text NOT NULL,
	section       text NOT NULL DEFAULT '',
	embedding     bytea NOT NULL,
	PRIMARY KEY (owner, scope_id, rel_path)
);
CREATE INDEX memory_vectors_scope_section ON memory_vectors (owner, scope_id, section);

-- Legacy items already migrated into the memory root, by the card id they
-- became, so a migrated card the owner deleted is not migrated again.
CREATE TABLE memory_migrated (
	owner       text NOT NULL,
	scope_id    text NOT NULL,
	source_key  text NOT NULL,
	migrated_at timestamptz NOT NULL,
	PRIMARY KEY (owner, scope_id, source_key)
);
