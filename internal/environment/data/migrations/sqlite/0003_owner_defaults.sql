-- Each owner's default machine, where a branch whose environment starts
-- empty starts; '' is a choice of none. No row: the owner never chose.
CREATE TABLE environment_owner_defaults (
	owner      TEXT PRIMARY KEY,
	machine_id TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
