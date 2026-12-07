-- Additive columns for exact manual-edit handoff adoption and slot dispatch
-- deadline. Existing last_tokens_json and last_generated_summaries_json remain
-- populated for lossless N-1 rollback.
ALTER TABLE memory_state ADD COLUMN handed_edits_json text NOT NULL DEFAULT '{}';
ALTER TABLE memory_state ADD COLUMN dispatch_deadline timestamptz;
