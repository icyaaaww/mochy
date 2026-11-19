CREATE TABLE machine_machines (
	id           text PRIMARY KEY,
	owner        text NOT NULL,
	origin       integer NOT NULL,
	public_key   bytea,
	fingerprint  text,
	install      text,
	name         text NOT NULL,
	meta         text NOT NULL,
	caps         text NOT NULL,
	proto_major  integer NOT NULL,
	proto_minor  integer NOT NULL,
	revoked_at   timestamptz,
	version      bigint NOT NULL
);
CREATE INDEX machine_machines_owner ON machine_machines (owner);
CREATE UNIQUE INDEX machine_machines_fingerprint ON machine_machines (fingerprint);

CREATE TABLE machine_holders (
	machine_id   text PRIMARY KEY,
	state        integer NOT NULL,
	epoch        bigint NOT NULL,
	process      text NOT NULL,
	grace_until  timestamptz,
	version      bigint NOT NULL
);

CREATE TABLE machine_calls (
	id               text PRIMARY KEY,
	machine_id       text NOT NULL,
	route            integer NOT NULL,
	op_kind          text NOT NULL,
	op_payload       bytea,
	caller_key       text NOT NULL,
	caller_gen       bigint NOT NULL,
	sealed           bytea,
	deadline         timestamptz NOT NULL,
	state            integer NOT NULL,
	dispatch_epoch   bigint NOT NULL,
	dispatch_process text NOT NULL,
	dispatched       boolean NOT NULL,
	base_offset      bigint NOT NULL,
	base_set         boolean NOT NULL,
	body_head        bigint NOT NULL,
	body_bytes       bigint NOT NULL,
	body_ended       boolean NOT NULL,
	outcome          text NOT NULL,
	ended_at         timestamptz,
	version          bigint NOT NULL
);
CREATE INDEX machine_calls_machine_state ON machine_calls (machine_id, state);
CREATE INDEX machine_calls_open_deadline ON machine_calls (state, deadline);

CREATE TABLE machine_bodies (
	key  text NOT NULL,
	seq  bigint NOT NULL,
	type text NOT NULL,
	ver  integer NOT NULL,
	data bytea,
	at   timestamptz NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE machine_bodies_heads (
	key       text PRIMARY KEY,
	head      bigint NOT NULL,
	fence_key text NOT NULL
);
