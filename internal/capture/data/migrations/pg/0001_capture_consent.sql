-- capture_consent carries the ledger's CAS version; its periods are rows
-- numbered from 1 per owner.
CREATE TABLE capture_consent (
	owner   text PRIMARY KEY,
	version bigint NOT NULL
);

CREATE TABLE capture_consent_periods (
	owner     text NOT NULL,
	n         bigint NOT NULL,
	opened_at timestamptz NOT NULL,
	closed_at timestamptz,
	PRIMARY KEY (owner, n)
);
