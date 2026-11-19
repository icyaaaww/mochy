CREATE TABLE memory_settings (
	owner      text PRIMARY KEY,
	enabled    boolean NOT NULL,
	epoch      bigint NOT NULL,
	reset_at   timestamptz,
	reset_head bigint NOT NULL,
	version    bigint NOT NULL
);
