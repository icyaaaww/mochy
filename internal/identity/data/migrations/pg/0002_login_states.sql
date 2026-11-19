CREATE TABLE identity_login_states (
	hash       bytea PRIMARY KEY,
	verifier   text NOT NULL,
	return_to  text NOT NULL,
	expires_at timestamptz NOT NULL
);
CREATE INDEX identity_login_states_expires ON identity_login_states (expires_at);
