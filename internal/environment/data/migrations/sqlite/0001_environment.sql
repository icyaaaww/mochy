CREATE TABLE environment_branches (
	branch_id     TEXT PRIMARY KEY,
	owner         TEXT NOT NULL,
	tree_id       TEXT NOT NULL,
	focus_machine TEXT NOT NULL,
	mounts        TEXT NOT NULL,
	version       INTEGER NOT NULL
);

CREATE TABLE environment_applied_approvals (
	run_id       TEXT NOT NULL,
	tool_call_id TEXT NOT NULL,
	branch_id    TEXT NOT NULL,
	PRIMARY KEY (run_id, tool_call_id)
);
