CREATE TABLE conv_trees (
	id           TEXT PRIMARY KEY,
	owner        TEXT NOT NULL,
	root         TEXT NOT NULL,
	import_key   TEXT,
	content_hash TEXT,
	created_at   INTEGER NOT NULL
);
CREATE UNIQUE INDEX conv_trees_import ON conv_trees (owner, import_key);

CREATE TABLE conv_branches (
	id          TEXT PRIMARY KEY,
	tree        TEXT NOT NULL,
	parent      TEXT NOT NULL,
	fork_branch TEXT NOT NULL,
	fork_seq    INTEGER NOT NULL,
	kind        TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	head        INTEGER NOT NULL,
	leaf        TEXT NOT NULL,
	deleted     INTEGER NOT NULL,
	child_epoch INTEGER NOT NULL,
	view        TEXT NOT NULL
);
CREATE INDEX conv_branches_tree ON conv_branches (tree);

CREATE TABLE conv_nodes (
	id     TEXT PRIMARY KEY,
	branch TEXT NOT NULL,
	seq    INTEGER NOT NULL,
	closed INTEGER NOT NULL
);
CREATE INDEX conv_nodes_branch ON conv_nodes (branch);

CREATE TABLE conv_metas (
	branch       TEXT PRIMARY KEY,
	kind         TEXT NOT NULL,
	title        TEXT NOT NULL,
	title_source TEXT NOT NULL,
	pinned       INTEGER NOT NULL,
	pinned_at    INTEGER,
	deleted      INTEGER NOT NULL,
	version      INTEGER NOT NULL
);

CREATE TABLE conv_log (
	key  TEXT NOT NULL,
	seq  INTEGER NOT NULL,
	type TEXT NOT NULL,
	ver  INTEGER NOT NULL,
	data BLOB,
	at   INTEGER NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE conv_log_heads (
	key       TEXT PRIMARY KEY,
	head      INTEGER NOT NULL,
	fence_key TEXT NOT NULL
);
