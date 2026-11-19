-- The purge of a deleted branch drops its executions by branch (D-rhr-2).
CREATE INDEX execution_executions_branch ON execution_executions (branch);
