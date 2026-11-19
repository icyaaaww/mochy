-- A deleted branch's purge schedule (D-rhr-2): deleted_at is when it was
-- deleted, purge_at when the purge next looks at its tree, NULL once
-- nothing is left to purge until another branch of the tree goes. A
-- branch deleted before this version has no deleted_at: this marks it due
-- now, the purge stamps it on that first look, and it then waits its
-- retention. One the previous version deletes after a rollback is stamped
-- when the purge next looks at its tree.
ALTER TABLE conv_branches ADD COLUMN deleted_at INTEGER;
ALTER TABLE conv_branches ADD COLUMN purge_at INTEGER;
UPDATE conv_branches SET purge_at = CAST(unixepoch('subsec') * 1000000 AS INTEGER) WHERE deleted <> 0;
CREATE INDEX conv_branches_purge ON conv_branches (purge_at) WHERE purge_at IS NOT NULL;
