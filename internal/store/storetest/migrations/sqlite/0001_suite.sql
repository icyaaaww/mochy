CREATE TABLE st_kv (
	k       TEXT PRIMARY KEY,
	v       TEXT NOT NULL,
	version INTEGER NOT NULL
);

CREATE TABLE st_log (
	key  TEXT NOT NULL,
	seq  INTEGER NOT NULL,
	type TEXT NOT NULL,
	ver  INTEGER NOT NULL,
	data BLOB,
	at   INTEGER NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE st_log_heads (
	key       TEXT PRIMARY KEY,
	head      INTEGER NOT NULL,
	fence_key TEXT NOT NULL
);

CREATE TABLE st_types (
	id INTEGER PRIMARY KEY,
	t  INTEGER,
	b  INTEGER,
	i  INTEGER,
	s  TEXT,
	bs BLOB,
	j  TEXT
);
