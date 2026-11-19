-- A branch's channel chain replaces the run pin, and a channel is chosen by
-- the fixed retry rule instead of an operator policy.
DROP TABLE model_run_pins;
DROP TABLE model_failover_policy;

CREATE TABLE model_routes (
	owner     TEXT NOT NULL,
	branch_id TEXT NOT NULL,
	state     TEXT NOT NULL,
	PRIMARY KEY (owner, branch_id)
);

-- One row per owner and channel (channel|upstream) whose retries were spent;
-- failed_at is unix milliseconds, a served call deletes the row.
CREATE TABLE model_channel_failures (
	owner     TEXT NOT NULL,
	channel   TEXT NOT NULL,
	failed_at INTEGER NOT NULL,
	PRIMARY KEY (owner, channel)
);
