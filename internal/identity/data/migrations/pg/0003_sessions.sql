CREATE TABLE identity_sessions (
	hash           bytea PRIMARY KEY,
	issuer         text NOT NULL,
	subject        text NOT NULL,
	email          text NOT NULL,
	email_verified boolean NOT NULL,
	created_at     timestamptz NOT NULL,
	renewed_at     timestamptz NOT NULL
);
CREATE INDEX identity_sessions_renewed ON identity_sessions (renewed_at);
