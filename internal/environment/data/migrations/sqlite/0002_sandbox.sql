-- A branch may focus a sandbox world: its WorldKey and the incarnation it
-- last used. A tree the agent granted the owner's other conversations (it
-- listed them all) has a row in environment_cross_session_trees.
ALTER TABLE environment_branches ADD COLUMN focus_sandbox_key TEXT NOT NULL DEFAULT '';
ALTER TABLE environment_branches ADD COLUMN focus_sandbox_handle TEXT NOT NULL DEFAULT '';

CREATE TABLE environment_cross_session_trees (
	tree_id TEXT PRIMARY KEY
);
