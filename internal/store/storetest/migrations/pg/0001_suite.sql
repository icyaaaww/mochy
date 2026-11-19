CREATE TABLE st_kv (
	k       text PRIMARY KEY,
	v       text NOT NULL,
	version bigint NOT NULL
);

CREATE TABLE st_log (
	key  text NOT NULL,
	seq  bigint NOT NULL,
	type text NOT NULL,
	ver  integer NOT NULL,
	data bytea,
	at   timestamptz NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE st_log_heads (
	key       text PRIMARY KEY,
	head      bigint NOT NULL,
	fence_key text NOT NULL
);

CREATE TABLE st_types (
	id bigint PRIMARY KEY,
	t  timestamptz,
	b  boolean,
	i  bigint,
	s  text,
	bs bytea,
	j  jsonb
);
