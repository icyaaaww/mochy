-- Deleting a branch walks up from the owner's live executions to find every
-- run on the deleted branches whose subtree still runs.
CREATE INDEX execution_executions_live_owner ON execution_executions (owner) WHERE state IN ('live', 'stopping');
