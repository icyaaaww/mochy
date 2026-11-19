-- A branch's channel chain replaces the run pin, and a channel is chosen by
-- the fixed retry rule instead of an operator policy.
DROP TABLE model_run_pins;
DROP TABLE model_failover_policy;

CREATE TABLE model_routes (
	owner     text NOT NULL,
	branch_id text NOT NULL,
	state     text NOT NULL,
	PRIMARY KEY (owner, branch_id)
);

-- One row per owner and channel (channel|upstream) whose retries were spent;
-- failed_at is unix milliseconds, a served call deletes the row.
CREATE TABLE model_channel_failures (
	owner     text NOT NULL,
	channel   text NOT NULL,
	failed_at bigint NOT NULL,
	PRIMARY KEY (owner, channel)
);
