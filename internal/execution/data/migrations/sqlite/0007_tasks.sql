-- A tool execution records the tool it runs and the model's call id, so the
-- task view (the executions that went to the background) shows them. A
-- delivery never returns to the foreground, so background is "ever went to
-- the background". Older rows keep the empty default.
ALTER TABLE execution_executions ADD COLUMN tool TEXT NOT NULL DEFAULT '';
ALTER TABLE execution_executions ADD COLUMN call_id TEXT NOT NULL DEFAULT '';
CREATE INDEX execution_runs_tree ON execution_runs (tree);
