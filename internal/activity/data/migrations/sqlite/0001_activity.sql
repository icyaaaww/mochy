-- activity_feeds is the per-owner AccountFeed; rev is its CAS token.
CREATE TABLE activity_feeds (
	owner   TEXT PRIMARY KEY,
	version INTEGER NOT NULL,
	horizon INTEGER NOT NULL,
	rev     INTEGER NOT NULL
);

-- activity_entries holds every branch's row, listed or not; body is the
-- rest of the Entry. title and preview are copies for Search.
CREATE TABLE activity_entries (
	branch     TEXT PRIMARY KEY,
	owner      TEXT NOT NULL,
	tree       TEXT NOT NULL,
	listed     INTEGER NOT NULL,
	changed_at INTEGER NOT NULL,
	title      TEXT NOT NULL,
	preview    TEXT NOT NULL,
	body       TEXT NOT NULL
);
CREATE INDEX activity_entries_owner_changed ON activity_entries (owner, changed_at);
CREATE INDEX activity_entries_tree ON activity_entries (tree);

CREATE TABLE activity_receipts (
	owner         TEXT NOT NULL,
	branch        TEXT NOT NULL,
	read_seq      INTEGER NOT NULL,
	manual_unread INTEGER NOT NULL,
	rev           INTEGER NOT NULL,
	PRIMARY KEY (owner, branch)
);

CREATE TABLE activity_tombstones (
	owner      TEXT NOT NULL,
	branch     TEXT NOT NULL,
	tree       TEXT NOT NULL,
	tree_gone  INTEGER NOT NULL,
	changed_at INTEGER NOT NULL,
	deleted_at INTEGER NOT NULL,
	PRIMARY KEY (owner, branch)
);
CREATE INDEX activity_tombstones_owner_changed ON activity_tombstones (owner, changed_at);
CREATE INDEX activity_tombstones_deleted ON activity_tombstones (deleted_at);
