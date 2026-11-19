CREATE TABLE model_unlinked (
	channel_id TEXT NOT NULL,
	upstream   TEXT NOT NULL,
	formats    INTEGER NOT NULL,
	PRIMARY KEY (channel_id, upstream)
);

ALTER TABLE model_channels ADD COLUMN endpoints TEXT NOT NULL DEFAULT '{}';
