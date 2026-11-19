-- capture_consent carries the ledger's CAS version; its periods are rows
-- numbered from 1 per owner.
CREATE TABLE capture_consent (
	owner   TEXT PRIMARY KEY,
	version INTEGER NOT NULL
);

CREATE TABLE capture_consent_periods (
	owner     TEXT NOT NULL,
	n         INTEGER NOT NULL,
	opened_at INTEGER NOT NULL,
	closed_at INTEGER,
	PRIMARY KEY (owner, n)
);
