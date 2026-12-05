-- monitors holds one row per Monitor: whose it is and which branch it
-- wakes (root_branch and root_tree are the user's conversation the panel
-- lists it in), when it checks (at, or interval_ms beats from anchor), the
-- optional check command with the world it was pinned to, and the progress
-- of its ticks. end_reason '' with ended_at NULL is an active monitor;
-- closed is set once its monitor.fire item has ended, when nothing reads
-- the row or releases from it any more, and monitor.purge deletes a
-- closed row a day after it ended. No column holds check output:
-- last_error is server-written text.
CREATE TABLE monitors (
	id              TEXT PRIMARY KEY,
	owner           TEXT NOT NULL,
	branch          TEXT NOT NULL,
	tree            TEXT NOT NULL,
	root_branch     TEXT NOT NULL,
	root_tree       TEXT NOT NULL,
	create_exec     TEXT NOT NULL,
	description     TEXT NOT NULL,
	prompt          TEXT NOT NULL,
	at              INTEGER,
	interval_ms     INTEGER,
	anchor          INTEGER,
	recurring       INTEGER NOT NULL,
	expires_at      INTEGER NOT NULL,
	command         TEXT NOT NULL,
	world_provider  TEXT NOT NULL,
	world_handle    TEXT NOT NULL,
	machine         TEXT NOT NULL,
	world_key       TEXT NOT NULL,
	end_reason      TEXT NOT NULL,
	ended_at        INTEGER,
	closed          INTEGER NOT NULL,
	next_at         INTEGER NOT NULL,
	last_tick_at    INTEGER,
	fires           INTEGER NOT NULL,
	check_errors    INTEGER NOT NULL,
	last_event_hash TEXT NOT NULL,
	last_checked_at INTEGER,
	last_fired_at   INTEGER,
	last_error      TEXT NOT NULL,
	created_at      INTEGER NOT NULL
);

CREATE UNIQUE INDEX monitors_create_exec ON monitors (create_exec);
CREATE INDEX monitors_tree ON monitors (owner, tree, ended_at);
CREATE INDEX monitors_root_tree ON monitors (owner, root_tree, ended_at);
CREATE INDEX monitors_closed ON monitors (ended_at) WHERE closed;
