CREATE TABLE agent_presets (
	owner    text NOT NULL,
	id       text NOT NULL,
	name     text NOT NULL,
	spec     text NOT NULL,
	version  bigint NOT NULL,
	PRIMARY KEY (owner, id)
);
CREATE UNIQUE INDEX agent_presets_name ON agent_presets (owner, name);

CREATE TABLE agent_drafts (
	owner         text NOT NULL,
	tree          text NOT NULL,
	base_kind     text NOT NULL,
	base_id       text NOT NULL,
	base_version  bigint NOT NULL,
	spec          text NOT NULL,
	version       bigint NOT NULL,
	PRIMARY KEY (owner, tree)
);
CREATE INDEX agent_drafts_tree ON agent_drafts (tree);
