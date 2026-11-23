-- A deployment-scoped random identity per owner's cloud space, used to
-- detect when a branch moves between different cloud spaces across sync.
CREATE TABLE files_spaces (
	owner      TEXT PRIMARY KEY,
	space_id   TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
