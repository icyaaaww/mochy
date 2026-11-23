-- A deployment-scoped random identity per owner's cloud space, used to
-- detect when a branch moves between different cloud spaces across sync.
CREATE TABLE files_spaces (
	owner      text PRIMARY KEY,
	space_id   text NOT NULL,
	created_at timestamptz NOT NULL
);
