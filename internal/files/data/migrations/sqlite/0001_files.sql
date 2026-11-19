CREATE TABLE files_objects (
	owner      TEXT NOT NULL,
	id         TEXT NOT NULL,
	use        TEXT NOT NULL,
	size       INTEGER NOT NULL,
	hash       TEXT NOT NULL,
	media_type TEXT NOT NULL,
	name       TEXT NOT NULL,
	target     TEXT NOT NULL,
	state      TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	idem_key   TEXT,
	version    INTEGER NOT NULL,
	PRIMARY KEY (owner, id)
);
CREATE UNIQUE INDEX files_objects_id ON files_objects (id);
CREATE UNIQUE INDEX files_objects_idem ON files_objects (owner, idem_key);

CREATE TABLE files_entries (
	owner      TEXT NOT NULL,
	path       TEXT NOT NULL,
	object_id  TEXT NOT NULL,
	size       INTEGER NOT NULL,
	hash       TEXT NOT NULL,
	media_type TEXT NOT NULL,
	PRIMARY KEY (owner, path)
);
