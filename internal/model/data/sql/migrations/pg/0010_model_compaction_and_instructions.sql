ALTER TABLE model_catalog ADD COLUMN compaction_mode text NOT NULL DEFAULT '';
ALTER TABLE model_catalog ADD COLUMN reference_model text NOT NULL DEFAULT '';
ALTER TABLE model_catalog ADD COLUMN instructions text NOT NULL DEFAULT '';
