-- One receipt per import, new tree or onto a branch: the owner's (source,
-- key) is one import, content_hash the server's hash of what it named,
-- nos the JSON array of the message numbers it wrote, which a repeat
-- returns. conv_trees.import_key is no longer written or read; it stays
-- for the previous version.
CREATE TABLE conv_imports (
	owner        text NOT NULL,
	source       text NOT NULL,
	key          text NOT NULL,
	content_hash text NOT NULL,
	tree         text NOT NULL,
	branch       text NOT NULL,
	nos          text NOT NULL,
	PRIMARY KEY (owner, source, key)
);
CREATE INDEX conv_imports_tree ON conv_imports (tree);

-- The import request counter of each owner: the window opened at started
-- and holds used requests.
CREATE TABLE conv_import_quota (
	owner   text PRIMARY KEY,
	started timestamptz NOT NULL,
	used    integer NOT NULL
);
