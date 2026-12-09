-- Additive column tracking in-flight desktop summary publishes for crash recovery
-- and reset fencing without re-entrant disk locks. Existing baseline columns
-- remain populated for lossless N-1 rollback.
ALTER TABLE memory_state ADD COLUMN pending_publish_json text NOT NULL DEFAULT '{}';
