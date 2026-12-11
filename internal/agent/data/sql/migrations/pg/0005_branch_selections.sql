CREATE TABLE agent_branch_selections (
	owner      text   NOT NULL,
	branch     text   NOT NULL,
	selection  text   NOT NULL,
	version    bigint NOT NULL,
	updated_at bigint NOT NULL,
	PRIMARY KEY (owner, branch)
);
