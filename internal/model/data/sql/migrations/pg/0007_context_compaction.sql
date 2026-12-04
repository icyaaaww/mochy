ALTER TABLE model_catalog ADD COLUMN max_output bigint NOT NULL DEFAULT 0;
ALTER TABLE model_catalog ADD COLUMN compaction_threshold bigint NOT NULL DEFAULT 0;
