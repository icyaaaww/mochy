CREATE TABLE agent_presets (
	owner    TEXT NOT NULL,
	id       TEXT NOT NULL,
	name     TEXT NOT NULL,
	spec     TEXT NOT NULL,
	version  INTEGER NOT NULL,
	PRIMARY KEY (owner, id)
);
CREATE UNIQUE INDEX agent_presets_name ON agent_presets (owner, name);

CREATE TABLE agent_drafts (
	owner         TEXT NOT NULL,
	tree          TEXT NOT NULL,
	base_kind     TEXT NOT NULL,
	base_id       TEXT NOT NULL,
	base_version  INTEGER NOT NULL,
	spec          TEXT NOT NULL,
	version       INTEGER NOT NULL,
	PRIMARY KEY (owner, tree)
);
CREATE INDEX agent_drafts_tree ON agent_drafts (tree);
