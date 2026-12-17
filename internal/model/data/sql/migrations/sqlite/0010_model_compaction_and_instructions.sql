ALTER TABLE model_catalog ADD COLUMN compaction_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE model_catalog ADD COLUMN reference_model TEXT NOT NULL DEFAULT '';
ALTER TABLE model_catalog ADD COLUMN instructions TEXT NOT NULL DEFAULT '';
