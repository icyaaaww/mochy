-- Expand-only migration for live env_locked, mounted_worlds, unmounted_machines,
-- neutral world naming, and source tree/branch metadata.

ALTER TABLE environment_branches ADD COLUMN env_locked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE environment_branches ADD COLUMN mounted_worlds TEXT NOT NULL DEFAULT '[]';
ALTER TABLE environment_branches ADD COLUMN unmounted_machines TEXT NOT NULL DEFAULT '[]';

ALTER TABLE environment_worlds ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE environment_worlds ADD COLUMN source_tree_id TEXT NOT NULL DEFAULT '';
ALTER TABLE environment_worlds ADD COLUMN source_branch_id TEXT NOT NULL DEFAULT '';
