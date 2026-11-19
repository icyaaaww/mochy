CREATE TABLE model_channels (
	id          TEXT PRIMARY KEY,
	owner       TEXT NOT NULL,
	name        TEXT NOT NULL,
	base_url    TEXT NOT NULL,
	format      TEXT NOT NULL,
	params      TEXT NOT NULL,
	loc_kind    TEXT NOT NULL,
	machine_id  TEXT NOT NULL,
	key_kind    TEXT NOT NULL,
	key_id      TEXT NOT NULL,
	key_payload BLOB,
	key_hint    TEXT NOT NULL,
	state       TEXT NOT NULL,
	version     INTEGER NOT NULL
);
CREATE INDEX model_channels_owner ON model_channels (owner, name);

CREATE TABLE model_catalog (
	id      TEXT PRIMARY KEY,
	owner   TEXT NOT NULL,
	name    TEXT NOT NULL,
	caps    TEXT NOT NULL,
	version INTEGER NOT NULL
);
CREATE INDEX model_catalog_owner ON model_catalog (owner, name);

CREATE TABLE model_bindings (
	model_id   TEXT NOT NULL,
	pos        INTEGER NOT NULL,
	channel_id TEXT NOT NULL,
	upstream   TEXT NOT NULL,
	PRIMARY KEY (model_id, pos)
);

CREATE TABLE model_run_pins (
	run_id     TEXT NOT NULL,
	model_id   TEXT NOT NULL,
	channel_id TEXT NOT NULL,
	version    INTEGER NOT NULL,
	PRIMARY KEY (run_id, model_id)
);

CREATE TABLE model_failover_policy (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	switch_on      TEXT NOT NULL,
	max_candidates INTEGER NOT NULL,
	version        INTEGER NOT NULL
);
