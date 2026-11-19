-- activity_feeds is the per-owner AccountFeed; rev is its CAS token.
CREATE TABLE activity_feeds (
	owner   text PRIMARY KEY,
	version bigint NOT NULL,
	horizon bigint NOT NULL,
	rev     bigint NOT NULL
);

-- activity_entries holds every branch's row, listed or not; body is the
-- rest of the Entry. title and preview are copies for Search.
CREATE TABLE activity_entries (
	branch     text PRIMARY KEY,
	owner      text NOT NULL,
	tree       text NOT NULL,
	listed     boolean NOT NULL,
	changed_at bigint NOT NULL,
	title      text NOT NULL,
	preview    text NOT NULL,
	body       text NOT NULL
);
CREATE INDEX activity_entries_owner_changed ON activity_entries (owner, changed_at);
CREATE INDEX activity_entries_tree ON activity_entries (tree);

CREATE TABLE activity_receipts (
	owner         text NOT NULL,
	branch        text NOT NULL,
	read_seq      bigint NOT NULL,
	manual_unread boolean NOT NULL,
	rev           bigint NOT NULL,
	PRIMARY KEY (owner, branch)
);

CREATE TABLE activity_tombstones (
	owner      text NOT NULL,
	branch     text NOT NULL,
	tree       text NOT NULL,
	tree_gone  boolean NOT NULL,
	changed_at bigint NOT NULL,
	deleted_at timestamptz NOT NULL,
	PRIMARY KEY (owner, branch)
);
CREATE INDEX activity_tombstones_owner_changed ON activity_tombstones (owner, changed_at);
CREATE INDEX activity_tombstones_deleted ON activity_tombstones (deleted_at);
