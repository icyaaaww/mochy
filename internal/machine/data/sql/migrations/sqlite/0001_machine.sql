CREATE TABLE machine_machines (
	id           TEXT PRIMARY KEY,
	owner        TEXT NOT NULL,
	origin       INTEGER NOT NULL,
	public_key   BLOB,
	fingerprint  TEXT,
	install      TEXT,
	name         TEXT NOT NULL,
	meta         TEXT NOT NULL,
	caps         TEXT NOT NULL,
	proto_major  INTEGER NOT NULL,
	proto_minor  INTEGER NOT NULL,
	revoked_at   INTEGER,
	version      INTEGER NOT NULL
);
CREATE INDEX machine_machines_owner ON machine_machines (owner);
CREATE UNIQUE INDEX machine_machines_fingerprint ON machine_machines (fingerprint);

CREATE TABLE machine_holders (
	machine_id   TEXT PRIMARY KEY,
	state        INTEGER NOT NULL,
	epoch        INTEGER NOT NULL,
	process      TEXT NOT NULL,
	grace_until  INTEGER,
	version      INTEGER NOT NULL
);

CREATE TABLE machine_calls (
	id               TEXT PRIMARY KEY,
	machine_id       TEXT NOT NULL,
	route            INTEGER NOT NULL,
	op_kind          TEXT NOT NULL,
	op_payload       BLOB,
	caller_key       TEXT NOT NULL,
	caller_gen       INTEGER NOT NULL,
	sealed           BLOB,
	deadline         INTEGER NOT NULL,
	state            INTEGER NOT NULL,
	dispatch_epoch   INTEGER NOT NULL,
	dispatch_process TEXT NOT NULL,
	dispatched       INTEGER NOT NULL,
	base_offset      INTEGER NOT NULL,
	base_set         INTEGER NOT NULL,
	body_head        INTEGER NOT NULL,
	body_bytes       INTEGER NOT NULL,
	body_ended       INTEGER NOT NULL,
	outcome          TEXT NOT NULL,
	ended_at         INTEGER,
	version          INTEGER NOT NULL
);
CREATE INDEX machine_calls_machine_state ON machine_calls (machine_id, state);
CREATE INDEX machine_calls_open_deadline ON machine_calls (state, deadline);

CREATE TABLE machine_bodies (
	key  TEXT NOT NULL,
	seq  INTEGER NOT NULL,
	type TEXT NOT NULL,
	ver  INTEGER NOT NULL,
	data BLOB,
	at   INTEGER NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE machine_bodies_heads (
	key       TEXT PRIMARY KEY,
	head      INTEGER NOT NULL,
	fence_key TEXT NOT NULL
);
