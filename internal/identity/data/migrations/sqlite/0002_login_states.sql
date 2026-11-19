CREATE TABLE identity_login_states (
	hash       BLOB PRIMARY KEY,
	verifier   TEXT NOT NULL,
	return_to  TEXT NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE INDEX identity_login_states_expires ON identity_login_states (expires_at);
