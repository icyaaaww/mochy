-- The list is per-branch rows plus one version row per tree, bumped under
-- its row lock by the writer's own transaction (M59, D-r1-4). The
-- per-owner feed, its tombstones and the rows' feed versions go.
CREATE TABLE activity_trees (
	owner   TEXT NOT NULL,
	tree    TEXT NOT NULL,
	version INTEGER NOT NULL,
	PRIMARY KEY (owner, tree)
);

DROP TABLE activity_feeds;
DROP TABLE activity_tombstones;
DROP INDEX activity_entries_owner_changed;
ALTER TABLE activity_entries DROP COLUMN changed_at;
CREATE INDEX activity_entries_owner_tree ON activity_entries (owner, tree);
