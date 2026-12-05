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
	id              text PRIMARY KEY,
	owner           text NOT NULL,
	branch          text NOT NULL,
	tree            text NOT NULL,
	root_branch     text NOT NULL,
	root_tree       text NOT NULL,
	create_exec     text NOT NULL,
	description     text NOT NULL,
	prompt          text NOT NULL,
	at              timestamptz,
	interval_ms     bigint,
	anchor          timestamptz,
	recurring       boolean NOT NULL,
	expires_at      timestamptz NOT NULL,
	command         text NOT NULL,
	world_provider  text NOT NULL,
	world_handle    text NOT NULL,
	machine         text NOT NULL,
	world_key       text NOT NULL,
	end_reason      text NOT NULL,
	ended_at        timestamptz,
	closed          boolean NOT NULL,
	next_at         timestamptz NOT NULL,
	last_tick_at    timestamptz,
	fires           bigint NOT NULL,
	check_errors    bigint NOT NULL,
	last_event_hash text NOT NULL,
	last_checked_at timestamptz,
	last_fired_at   timestamptz,
	last_error      text NOT NULL,
	created_at      timestamptz NOT NULL
);

CREATE UNIQUE INDEX monitors_create_exec ON monitors (create_exec);
CREATE INDEX monitors_tree ON monitors (owner, tree, ended_at);
CREATE INDEX monitors_root_tree ON monitors (owner, root_tree, ended_at);
CREATE INDEX monitors_closed ON monitors (ended_at) WHERE closed;
