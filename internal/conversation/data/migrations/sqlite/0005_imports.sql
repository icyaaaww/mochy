-- One receipt per import, new tree or onto a branch: the owner's (source,
-- key) is one import, content_hash the server's hash of what it named,
-- nos the JSON array of the message numbers it wrote, which a repeat
-- returns. conv_trees.import_key is no longer written or read; it stays
-- for the previous version.
CREATE TABLE conv_imports (
	owner        TEXT NOT NULL,
	source       TEXT NOT NULL,
	key          TEXT NOT NULL,
	content_hash TEXT NOT NULL,
	tree         TEXT NOT NULL,
	branch       TEXT NOT NULL,
	nos          TEXT NOT NULL,
	PRIMARY KEY (owner, source, key)
);
CREATE INDEX conv_imports_tree ON conv_imports (tree);

-- The import request counter of each owner: the window opened at started
-- and holds used requests.
CREATE TABLE conv_import_quota (
	owner   TEXT PRIMARY KEY,
	started INTEGER NOT NULL,
	used    INTEGER NOT NULL
);
