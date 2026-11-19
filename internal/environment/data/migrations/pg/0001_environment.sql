CREATE TABLE environment_branches (
	branch_id     text PRIMARY KEY,
	owner         text NOT NULL,
	tree_id       text NOT NULL,
	focus_machine text NOT NULL,
	mounts        text NOT NULL,
	version       bigint NOT NULL
);

CREATE TABLE environment_applied_approvals (
	run_id       text NOT NULL,
	tool_call_id text NOT NULL,
	branch_id    text NOT NULL,
	PRIMARY KEY (run_id, tool_call_id)
);
