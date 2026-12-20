-- Expand-only migration for execution worlds, isolation boundaries,
-- activity holds, provider daemon binding, and preview grants/tickets.

ALTER TABLE environment_branches ADD COLUMN trust text NOT NULL DEFAULT '';
ALTER TABLE environment_branches ADD COLUMN boundary_id text NOT NULL DEFAULT '';
ALTER TABLE environment_branches ADD COLUMN focus_world_id text NOT NULL DEFAULT '';

CREATE TABLE environment_provider_state (
	provider   text PRIMARY KEY,
	daemon_id  text NOT NULL,
	updated_at timestamptz NOT NULL
);

CREATE TABLE environment_worlds (
	id              text PRIMARY KEY,
	owner           text NOT NULL,
	provider        text NOT NULL,
	daemon_id       text NOT NULL DEFAULT '',
	world_key       text NOT NULL,
	container_name  text NOT NULL DEFAULT '',
	handle          text NOT NULL DEFAULT '',
	trust           text NOT NULL,
	boundary_id     text NOT NULL DEFAULT '',
	persistent      boolean NOT NULL,
	is_default      boolean NOT NULL,
	capability_tier text NOT NULL DEFAULT 'standard',
	profile         text NOT NULL DEFAULT 'default',
	network_mode    text NOT NULL DEFAULT '',
	image           text NOT NULL DEFAULT '',
	home_dir        text NOT NULL DEFAULT '',
	startup_cmd     text NOT NULL DEFAULT '',
	machine_id       text NOT NULL DEFAULT '',
	mac_address      text NOT NULL DEFAULT '',
	volume_name      text NOT NULL DEFAULT '',
	legacy_no_volume boolean NOT NULL DEFAULT false,
	creating_by      text NOT NULL DEFAULT '',
	creating_at     timestamptz,
	stopping_by     text NOT NULL DEFAULT '',
	stopping_at     timestamptz,
	reclaiming_by   text NOT NULL DEFAULT '',
	reclaiming_at   timestamptz,
	last_active_at  timestamptz NOT NULL,
	stopped_at      timestamptz,
	reclaimed_at    timestamptz,
	created_at      timestamptz NOT NULL,
	updated_at      timestamptz NOT NULL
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
	world_id       text NOT NULL,
	hold_key       text NOT NULL,
	kind           text NOT NULL,
	prevents_sleep boolean NOT NULL,
	holder         text NOT NULL DEFAULT '',
	attempt_id     text NOT NULL DEFAULT '',
	created_at     timestamptz NOT NULL,
	PRIMARY KEY (world_id, hold_key)
);

CREATE INDEX environment_world_holds_holder
	ON environment_world_holds (holder)
	WHERE holder <> '';

CREATE TABLE environment_previews (
	id           text PRIMARY KEY,
	target_kind  text NOT NULL,
	world_id     text NOT NULL DEFAULT '',
	machine_id   text NOT NULL DEFAULT '',
	owner        text NOT NULL,
	port         integer NOT NULL,
	initial_path text NOT NULL DEFAULT '/',
	title        text NOT NULL DEFAULT '',
	expires_at   timestamptz NOT NULL,
	revoked_at   timestamptz,
	created_at   timestamptz NOT NULL
);

CREATE INDEX environment_previews_owner
	ON environment_previews (owner, revoked_at, expires_at);

CREATE INDEX environment_previews_world
	ON environment_previews (world_id);

CREATE TABLE environment_preview_tickets (
	nonce              text PRIMARY KEY,
	preview_id         text NOT NULL,
	owner              text NOT NULL,
	session_id         text NOT NULL DEFAULT '',
	session_expires_at timestamptz,
	expires_at         timestamptz NOT NULL,
	used_at            timestamptz
);

CREATE INDEX environment_preview_tickets_expires
	ON environment_preview_tickets (expires_at);
