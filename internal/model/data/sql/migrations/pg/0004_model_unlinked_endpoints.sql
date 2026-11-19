CREATE TABLE model_unlinked (
	channel_id text NOT NULL,
	upstream   text NOT NULL,
	formats    bigint NOT NULL,
	PRIMARY KEY (channel_id, upstream)
);

ALTER TABLE model_channels ADD COLUMN endpoints text NOT NULL DEFAULT '{}';
