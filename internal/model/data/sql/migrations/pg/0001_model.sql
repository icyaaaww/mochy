CREATE TABLE model_channels (
	id          text PRIMARY KEY,
	owner       text NOT NULL,
	name        text NOT NULL,
	base_url    text NOT NULL,
	format      text NOT NULL,
	params      text NOT NULL,
	loc_kind    text NOT NULL,
	machine_id  text NOT NULL,
	key_kind    text NOT NULL,
	key_id      text NOT NULL,
	key_payload bytea,
	key_hint    text NOT NULL,
	state       text NOT NULL,
	version     bigint NOT NULL
);
CREATE INDEX model_channels_owner ON model_channels (owner, name);

CREATE TABLE model_catalog (
	id      text PRIMARY KEY,
	owner   text NOT NULL,
	name    text NOT NULL,
	caps    text NOT NULL,
	version bigint NOT NULL
);
CREATE INDEX model_catalog_owner ON model_catalog (owner, name);

CREATE TABLE model_bindings (
	model_id   text NOT NULL,
	pos        bigint NOT NULL,
	channel_id text NOT NULL,
	upstream   text NOT NULL,
	PRIMARY KEY (model_id, pos)
);

CREATE TABLE model_run_pins (
	run_id     text NOT NULL,
	model_id   text NOT NULL,
	channel_id text NOT NULL,
	version    bigint NOT NULL,
	PRIMARY KEY (run_id, model_id)
);

CREATE TABLE model_failover_policy (
	id             bigint PRIMARY KEY CHECK (id = 1),
	switch_on      text NOT NULL,
	max_candidates bigint NOT NULL,
	version        bigint NOT NULL
);
