CREATE TABLE identity_accounts (
	issuer       TEXT NOT NULL,
	subject      TEXT NOT NULL,
	owner        TEXT NOT NULL,
	authority    TEXT NOT NULL,
	display_name TEXT NOT NULL,
	avatar_kind  TEXT NOT NULL,
	avatar_url   TEXT NOT NULL,
	avatar_key   TEXT NOT NULL,
	version      INTEGER NOT NULL,
	PRIMARY KEY (issuer, subject)
);
CREATE UNIQUE INDEX identity_accounts_owner ON identity_accounts (owner);

CREATE TABLE identity_tickets (
	hash            BLOB PRIMARY KEY,
	owner           TEXT NOT NULL,
	subject         TEXT NOT NULL,
	display_name    TEXT NOT NULL,
	admin           INTEGER NOT NULL,
	session_id      TEXT NOT NULL,
	session_expires INTEGER,
	expires_at      INTEGER NOT NULL
);
CREATE INDEX identity_tickets_expires ON identity_tickets (expires_at);
