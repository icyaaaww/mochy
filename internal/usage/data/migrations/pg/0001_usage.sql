CREATE TABLE usage_records (
	request_id       text PRIMARY KEY,
	owner            text NOT NULL,
	tree_id          text NOT NULL,
	branch_id        text NOT NULL,
	run_id           text NOT NULL,
	root_run_id      text NOT NULL,
	parent_run_id    text NOT NULL,
	lease_key        text NOT NULL,
	lease_gen        bigint NOT NULL,
	purpose          text NOT NULL,
	catalog_model_id text NOT NULL,
	channel_id       text NOT NULL,
	upstream_model   text NOT NULL,
	thinking_level   text NOT NULL,
	started_at       timestamptz NOT NULL,
	status           text NOT NULL,
	known            boolean NOT NULL,
	input            bigint NOT NULL,
	cached_input     bigint NOT NULL,
	cache_write      bigint NOT NULL,
	output           bigint NOT NULL,
	reasoning        bigint NOT NULL,
	late             boolean NOT NULL,
	ended_at         timestamptz,
	version          bigint NOT NULL
);
CREATE INDEX usage_records_open_attempt ON usage_records (lease_key, lease_gen) WHERE status = 'open';
CREATE INDEX usage_records_owner_started ON usage_records (owner, started_at, request_id);

CREATE TABLE usage_owner_hourly (
	owner            text NOT NULL,
	hour             timestamptz NOT NULL,
	catalog_model_id text NOT NULL,
	channel_id       text NOT NULL,
	n_open           bigint NOT NULL,
	n_interrupted    bigint NOT NULL,
	n_completed      bigint NOT NULL,
	n_failed         bigint NOT NULL,
	n_cancelled      bigint NOT NULL,
	input            bigint NOT NULL,
	cached_input     bigint NOT NULL,
	cache_write      bigint NOT NULL,
	output           bigint NOT NULL,
	reasoning        bigint NOT NULL,
	PRIMARY KEY (owner, hour, catalog_model_id, channel_id)
);

CREATE TABLE usage_tree (
	owner            text NOT NULL,
	tree_id          text NOT NULL,
	catalog_model_id text NOT NULL,
	n_open           bigint NOT NULL,
	n_interrupted    bigint NOT NULL,
	n_completed      bigint NOT NULL,
	n_failed         bigint NOT NULL,
	n_cancelled      bigint NOT NULL,
	input            bigint NOT NULL,
	cached_input     bigint NOT NULL,
	cache_write      bigint NOT NULL,
	output           bigint NOT NULL,
	reasoning        bigint NOT NULL,
	PRIMARY KEY (owner, tree_id, catalog_model_id)
);

CREATE TABLE usage_run (
	owner            text NOT NULL,
	run_id           text NOT NULL,
	scope            text NOT NULL,
	parent_run_id    text NOT NULL,
	n_open           bigint NOT NULL,
	n_interrupted    bigint NOT NULL,
	n_completed      bigint NOT NULL,
	n_failed         bigint NOT NULL,
	n_cancelled      bigint NOT NULL,
	input            bigint NOT NULL,
	cached_input     bigint NOT NULL,
	cache_write      bigint NOT NULL,
	output           bigint NOT NULL,
	reasoning        bigint NOT NULL,
	PRIMARY KEY (owner, run_id, scope)
);
CREATE INDEX usage_run_parent ON usage_run (owner, parent_run_id) WHERE scope = 'self';
