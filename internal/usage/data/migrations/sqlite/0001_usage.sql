CREATE TABLE usage_records (
	request_id       TEXT PRIMARY KEY,
	owner            TEXT NOT NULL,
	tree_id          TEXT NOT NULL,
	branch_id        TEXT NOT NULL,
	run_id           TEXT NOT NULL,
	root_run_id      TEXT NOT NULL,
	parent_run_id    TEXT NOT NULL,
	lease_key        TEXT NOT NULL,
	lease_gen        INTEGER NOT NULL,
	purpose          TEXT NOT NULL,
	catalog_model_id TEXT NOT NULL,
	channel_id       TEXT NOT NULL,
	upstream_model   TEXT NOT NULL,
	thinking_level   TEXT NOT NULL,
	started_at       INTEGER NOT NULL,
	status           TEXT NOT NULL,
	known            INTEGER NOT NULL,
	input            INTEGER NOT NULL,
	cached_input     INTEGER NOT NULL,
	cache_write      INTEGER NOT NULL,
	output           INTEGER NOT NULL,
	reasoning        INTEGER NOT NULL,
	late             INTEGER NOT NULL,
	ended_at         INTEGER,
	version          INTEGER NOT NULL
);
CREATE INDEX usage_records_open_attempt ON usage_records (lease_key, lease_gen) WHERE status = 'open';
CREATE INDEX usage_records_owner_started ON usage_records (owner, started_at, request_id);

CREATE TABLE usage_owner_hourly (
	owner            TEXT NOT NULL,
	hour             INTEGER NOT NULL,
	catalog_model_id TEXT NOT NULL,
	channel_id       TEXT NOT NULL,
	n_open           INTEGER NOT NULL,
	n_interrupted    INTEGER NOT NULL,
	n_completed      INTEGER NOT NULL,
	n_failed         INTEGER NOT NULL,
	n_cancelled      INTEGER NOT NULL,
	input            INTEGER NOT NULL,
	cached_input     INTEGER NOT NULL,
	cache_write      INTEGER NOT NULL,
	output           INTEGER NOT NULL,
	reasoning        INTEGER NOT NULL,
	PRIMARY KEY (owner, hour, catalog_model_id, channel_id)
);

CREATE TABLE usage_tree (
	owner            TEXT NOT NULL,
	tree_id          TEXT NOT NULL,
	catalog_model_id TEXT NOT NULL,
	n_open           INTEGER NOT NULL,
	n_interrupted    INTEGER NOT NULL,
	n_completed      INTEGER NOT NULL,
	n_failed         INTEGER NOT NULL,
	n_cancelled      INTEGER NOT NULL,
	input            INTEGER NOT NULL,
	cached_input     INTEGER NOT NULL,
	cache_write      INTEGER NOT NULL,
	output           INTEGER NOT NULL,
	reasoning        INTEGER NOT NULL,
	PRIMARY KEY (owner, tree_id, catalog_model_id)
);

CREATE TABLE usage_run (
	owner            TEXT NOT NULL,
	run_id           TEXT NOT NULL,
	scope            TEXT NOT NULL,
	parent_run_id    TEXT NOT NULL,
	n_open           INTEGER NOT NULL,
	n_interrupted    INTEGER NOT NULL,
	n_completed      INTEGER NOT NULL,
	n_failed         INTEGER NOT NULL,
	n_cancelled      INTEGER NOT NULL,
	input            INTEGER NOT NULL,
	cached_input     INTEGER NOT NULL,
	cache_write      INTEGER NOT NULL,
	output           INTEGER NOT NULL,
	reasoning        INTEGER NOT NULL,
	PRIMARY KEY (owner, run_id, scope)
);
CREATE INDEX usage_run_parent ON usage_run (owner, parent_run_id) WHERE scope = 'self';
