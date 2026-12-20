-- Expand-only migration for live env_locked, mounted_worlds, unmounted_machines,
-- neutral world naming, and source tree/branch metadata.

ALTER TABLE environment_branches ADD COLUMN env_locked boolean NOT NULL DEFAULT false;
ALTER TABLE environment_branches ADD COLUMN mounted_worlds text NOT NULL DEFAULT '[]';
ALTER TABLE environment_branches ADD COLUMN unmounted_machines text NOT NULL DEFAULT '[]';

ALTER TABLE environment_worlds ADD COLUMN name text NOT NULL DEFAULT '';
ALTER TABLE environment_worlds ADD COLUMN source_tree_id text NOT NULL DEFAULT '';
ALTER TABLE environment_worlds ADD COLUMN source_branch_id text NOT NULL DEFAULT '';
