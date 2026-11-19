ALTER TABLE model_channels ADD COLUMN client_key TEXT NOT NULL DEFAULT '';
ALTER TABLE model_channels ADD COLUMN formats TEXT NOT NULL DEFAULT '[]';
ALTER TABLE model_channels ADD COLUMN inline_images INTEGER NOT NULL DEFAULT 0;
UPDATE model_channels SET client_key = id, formats = '["' || format || '"]';
CREATE UNIQUE INDEX model_channels_client_key ON model_channels (owner, client_key);

ALTER TABLE model_catalog ADD COLUMN client_key TEXT NOT NULL DEFAULT '';
ALTER TABLE model_catalog ADD COLUMN context_window INTEGER NOT NULL DEFAULT 0;
ALTER TABLE model_catalog ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
ALTER TABLE model_catalog ADD COLUMN priority TEXT NOT NULL DEFAULT '{}';
UPDATE model_catalog SET client_key = id;
CREATE UNIQUE INDEX model_catalog_client_key ON model_catalog (owner, client_key);

ALTER TABLE model_bindings ADD COLUMN formats INTEGER NOT NULL DEFAULT 0;
CREATE INDEX model_bindings_channel ON model_bindings (channel_id);

CREATE TABLE model_channel_order (
	owner      TEXT NOT NULL,
	channel_id TEXT NOT NULL,
	pos        INTEGER NOT NULL,
	PRIMARY KEY (owner, channel_id)
);

CREATE TABLE model_defaults_done (
	owner TEXT PRIMARY KEY
);

CREATE TABLE model_settings (
	owner                 TEXT PRIMARY KEY,
	manual_channel_switch INTEGER NOT NULL
);
