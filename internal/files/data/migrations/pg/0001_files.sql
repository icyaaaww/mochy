CREATE TABLE files_objects (
	owner      text NOT NULL,
	id         text NOT NULL,
	use        text NOT NULL,
	size       bigint NOT NULL,
	hash       text NOT NULL,
	media_type text NOT NULL,
	name       text NOT NULL,
	target     text COLLATE "C" NOT NULL,
	state      text NOT NULL,
	expires_at timestamptz NOT NULL,
	idem_key   text,
	version    bigint NOT NULL,
	PRIMARY KEY (owner, id)
);
CREATE UNIQUE INDEX files_objects_id ON files_objects (id);
CREATE UNIQUE INDEX files_objects_idem ON files_objects (owner, idem_key);

CREATE TABLE files_entries (
	owner      text NOT NULL,
	path       text COLLATE "C" NOT NULL,
	object_id  text NOT NULL,
	size       bigint NOT NULL,
	hash       text NOT NULL,
	media_type text NOT NULL,
	PRIMARY KEY (owner, path)
);
