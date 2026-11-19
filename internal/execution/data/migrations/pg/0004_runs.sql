-- A run is its root execution (M59 step 4, D-r4-1, D-r4-10). What only a
-- run has lives in execution_runs, keyed by the root ExecID; the writer
-- slot is a partial unique index on the run executions.
--
-- Destructive (D-r4-23): old RunIDs differ from their root ExecIDs and are
-- not renumbered, so run-time state is cleared. History, usage and memory
-- stay; work and inbox clear their own run-time rows.
DELETE FROM execution_stream;
DELETE FROM execution_stream_heads;
DELETE FROM execution_pending;
DELETE FROM execution_pending_heads;
DELETE FROM execution_early_stops;
DELETE FROM execution_executions;

ALTER TABLE execution_executions ADD COLUMN started_at timestamptz NOT NULL DEFAULT now();
CREATE UNIQUE INDEX execution_executions_writer_slot ON execution_executions (branch)
	WHERE kind = 'run' AND state IN ('live', 'stopping');
CREATE INDEX execution_executions_runs ON execution_executions (branch) WHERE kind = 'run';

-- A run's phase is its root execution's state and outcome; nothing here
-- repeats it (D-r4-1, D-r4-4).
CREATE TABLE execution_runs (
	seq           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id            text NOT NULL UNIQUE,
	owner         text NOT NULL,
	tree          text NOT NULL,
	admit_key     text NOT NULL,
	request_hash  bytea NOT NULL,
	run_kind      text NOT NULL,
	mode          text NOT NULL,
	config_body   bytea NOT NULL,
	config_hash   bytea NOT NULL,
	config_schema bigint NOT NULL,
	fg_window_ms  bigint NOT NULL,
	root_branch   text NOT NULL,
	woken_for     bigint NOT NULL,
	admitted_at   timestamptz NOT NULL
);
CREATE UNIQUE INDEX execution_runs_owner_key ON execution_runs (owner, admit_key);
CREATE INDEX execution_runs_owner ON execution_runs (owner, seq);

-- run's own tables held the old runs and delegation edges; a delegation
-- is now a run execution with a parent (D-r4-1, D-r4-23).
DROP TABLE IF EXISTS run_delegations;
DROP TABLE IF EXISTS run_runs;
