-- Expand-only migration for execution worlds, isolation boundaries,
-- activity holds, provider daemon binding, and preview grants/tickets.
-- Timestamps are UTC microseconds (INTEGER), booleans are INTEGER (0/1).

ALTER TABLE environment_branches ADD COLUMN trust TEXT NOT NULL DEFAULT '';
ALTER TABLE environment_branches ADD COLUMN boundary_id TEXT NOT NULL DEFAULT '';
ALTER TABLE environment_branches ADD COLUMN focus_world_id TEXT NOT NULL DEFAULT '';

CREATE TABLE environment_provider_state (
	provider   TEXT PRIMARY KEY,
	daemon_id  TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE environment_worlds (
	id              TEXT PRIMARY KEY,
	owner           TEXT NOT NULL,
	provider        TEXT NOT NULL,
	daemon_id       TEXT NOT NULL DEFAULT '',
	world_key       TEXT NOT NULL,
	container_name  TEXT NOT NULL DEFAULT '',
	handle          TEXT NOT NULL DEFAULT '',
	trust           TEXT NOT NULL,
	boundary_id     TEXT NOT NULL DEFAULT '',
	persistent      INTEGER NOT NULL,
	is_default      INTEGER NOT NULL,
	capability_tier TEXT NOT NULL DEFAULT 'standard',
	profile         TEXT NOT NULL DEFAULT 'default',
	network_mode    TEXT NOT NULL DEFAULT '',
	image           TEXT NOT NULL DEFAULT '',
	home_dir        TEXT NOT NULL DEFAULT '',
	startup_cmd     TEXT NOT NULL DEFAULT '',
	machine_id       TEXT NOT NULL DEFAULT '',
	mac_address      TEXT NOT NULL DEFAULT '',
	volume_name      TEXT NOT NULL DEFAULT '',
	legacy_no_volume INTEGER NOT NULL DEFAULT 0,
	creating_by      TEXT NOT NULL DEFAULT '',
	creating_at     INTEGER,
	stopping_by     TEXT NOT NULL DEFAULT '',
	stopping_at     INTEGER,
	reclaiming_by   TEXT NOT NULL DEFAULT '',
	reclaiming_at   INTEGER,
	last_active_at  INTEGER NOT NULL,
	stopped_at      INTEGER,
	reclaimed_at    INTEGER,
	created_at      INTEGER NOT NULL,
	updated_at      INTEGER NOT NULL
);

CREATE UNIQUE INDEX environment_worlds_provider_key_live
	ON environment_worlds (provider, world_key)
	WHERE reclaimed_at IS NULL;

CREATE UNIQUE INDEX environment_worlds_owner_primary_live
	ON environment_worlds (owner)
	WHERE trust = 'personal' AND persistent = true AND is_default = true AND reclaimed_at IS NULL;

CREATE INDEX environment_worlds_owner_live
	ON environment_worlds (owner, reclaimed_at);

CREATE INDEX environment_worlds_sweep
	ON environment_worlds (reclaimed_at, last_active_at);

CREATE TABLE environment_world_holds (
	world_id       TEXT NOT NULL,
	hold_key       TEXT NOT NULL,
	kind           TEXT NOT NULL,
	prevents_sleep INTEGER NOT NULL,
	holder         TEXT NOT NULL DEFAULT '',
	attempt_id     TEXT NOT NULL DEFAULT '',
	created_at     INTEGER NOT NULL,
	PRIMARY KEY (world_id, hold_key)
);

CREATE INDEX environment_world_holds_holder
	ON environment_world_holds (holder)
	WHERE holder <> '';

CREATE TABLE environment_previews (
	id           TEXT PRIMARY KEY,
	target_kind  TEXT NOT NULL,
	world_id     TEXT NOT NULL DEFAULT '',
	machine_id   TEXT NOT NULL DEFAULT '',
	owner        TEXT NOT NULL,
	port         INTEGER NOT NULL,
	initial_path TEXT NOT NULL DEFAULT '/',
	title        TEXT NOT NULL DEFAULT '',
	expires_at   INTEGER NOT NULL,
	revoked_at   INTEGER,
	created_at   INTEGER NOT NULL
);

CREATE INDEX environment_previews_owner
	ON environment_previews (owner, revoked_at, expires_at);

CREATE INDEX environment_previews_world
	ON environment_previews (world_id);

CREATE TABLE environment_preview_tickets (
	nonce              TEXT PRIMARY KEY,
	preview_id         TEXT NOT NULL,
	owner              TEXT NOT NULL,
	session_id         TEXT NOT NULL DEFAULT '',
	session_expires_at INTEGER,
	expires_at         INTEGER NOT NULL,
	used_at            INTEGER
);

CREATE INDEX environment_preview_tickets_expires
	ON environment_preview_tickets (expires_at);
