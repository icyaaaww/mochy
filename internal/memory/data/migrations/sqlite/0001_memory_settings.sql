CREATE TABLE memory_settings (
	owner      TEXT PRIMARY KEY,
	enabled    INTEGER NOT NULL,
	epoch      INTEGER NOT NULL,
	reset_at   INTEGER,
	reset_head INTEGER NOT NULL,
	version    INTEGER NOT NULL
);
