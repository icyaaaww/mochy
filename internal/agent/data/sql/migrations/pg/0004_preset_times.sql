-- When each preset was first and last written, in unix milliseconds; 0 for
-- a row written before they were kept.
ALTER TABLE agent_presets ADD COLUMN created_at bigint NOT NULL DEFAULT 0;
ALTER TABLE agent_presets ADD COLUMN updated_at bigint NOT NULL DEFAULT 0;
