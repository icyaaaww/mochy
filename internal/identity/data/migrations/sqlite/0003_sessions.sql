CREATE TABLE identity_sessions (
	hash           BLOB PRIMARY KEY,
	issuer         TEXT NOT NULL,
	subject        TEXT NOT NULL,
	email          TEXT NOT NULL,
	email_verified INTEGER NOT NULL,
	created_at     INTEGER NOT NULL,
	renewed_at     INTEGER NOT NULL
);
CREATE INDEX identity_sessions_renewed ON identity_sessions (renewed_at);
