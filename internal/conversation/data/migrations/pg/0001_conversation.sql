CREATE TABLE conv_trees (
	id           text PRIMARY KEY,
	owner        text NOT NULL,
	root         text NOT NULL,
	import_key   text,
	content_hash text,
	created_at   timestamptz NOT NULL
);
CREATE UNIQUE INDEX conv_trees_import ON conv_trees (owner, import_key);

CREATE TABLE conv_branches (
	id          text PRIMARY KEY,
	tree        text NOT NULL,
	parent      text NOT NULL,
	fork_branch text NOT NULL,
	fork_seq    bigint NOT NULL,
	kind        text NOT NULL,
	created_at  timestamptz NOT NULL,
	head        bigint NOT NULL,
	leaf        text NOT NULL,
	deleted     boolean NOT NULL,
	child_epoch bigint NOT NULL,
	view        text NOT NULL
);
CREATE INDEX conv_branches_tree ON conv_branches (tree);

CREATE TABLE conv_nodes (
	id     text PRIMARY KEY,
	branch text NOT NULL,
	seq    bigint NOT NULL,
	closed boolean NOT NULL
);
CREATE INDEX conv_nodes_branch ON conv_nodes (branch);

CREATE TABLE conv_metas (
	branch       text PRIMARY KEY,
	kind         text NOT NULL,
	title        text NOT NULL,
	title_source text NOT NULL,
	pinned       boolean NOT NULL,
	pinned_at    timestamptz,
	deleted      boolean NOT NULL,
	version      bigint NOT NULL
);

CREATE TABLE conv_log (
	key  text NOT NULL,
	seq  bigint NOT NULL,
	type text NOT NULL,
	ver  integer NOT NULL,
	data bytea,
	at   timestamptz NOT NULL,
	PRIMARY KEY (key, seq)
);

CREATE TABLE conv_log_heads (
	key       text PRIMARY KEY,
	head      bigint NOT NULL,
	fence_key text NOT NULL
);
