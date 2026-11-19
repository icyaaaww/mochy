CREATE TABLE identity_accounts (
	issuer       text NOT NULL,
	subject      text NOT NULL,
	owner        text NOT NULL,
	authority    text NOT NULL,
	display_name text NOT NULL,
	avatar_kind  text NOT NULL,
	avatar_url   text NOT NULL,
	avatar_key   text NOT NULL,
	version      bigint NOT NULL,
	PRIMARY KEY (issuer, subject)
);
CREATE UNIQUE INDEX identity_accounts_owner ON identity_accounts (owner);

CREATE TABLE identity_tickets (
	hash            bytea PRIMARY KEY,
	owner           text NOT NULL,
	subject         text NOT NULL,
	display_name    text NOT NULL,
	admin           boolean NOT NULL,
	session_id      text NOT NULL,
	session_expires timestamptz,
	expires_at      timestamptz NOT NULL
);
CREATE INDEX identity_tickets_expires ON identity_tickets (expires_at);
