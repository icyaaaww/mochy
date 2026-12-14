-- Only background tasks participate in the owner's task list.
CREATE INDEX execution_background_tasks ON execution_executions (owner, started_at, id)
    WHERE delivery = 'background';
