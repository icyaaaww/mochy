-- A command the model reads (exec_command, write_stdin, TaskStop) keeps how
-- far the model has read its output and whether that read saw its exit:
-- the next read returns only what follows, and an exit the model already
-- read is not notified again. reader is the execution of a read in flight,
-- which the command's end waits out. cancel_requested_at is when a stop was
-- recorded; the task view shows it while the task still runs.
ALTER TABLE execution_executions ADD COLUMN read_offset bigint NOT NULL DEFAULT 0;
ALTER TABLE execution_executions ADD COLUMN read_exit integer NOT NULL DEFAULT 0;
ALTER TABLE execution_executions ADD COLUMN reader text NOT NULL DEFAULT '';
ALTER TABLE execution_executions ADD COLUMN cancel_requested_at timestamptz;
