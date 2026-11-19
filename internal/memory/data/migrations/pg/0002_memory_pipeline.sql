-- The memory pipeline's state, upstream's state database (state/memory_migrations
-- 0001 and 0002) per owner. memory_stage1_outputs is upstream's stage1_outputs
-- column for column; memory_stage1_progress keeps the one fact of upstream's
-- jobs table that outlives a job, the watermark a session was last processed at;
-- memory_consolidation_progress is upstream's consolidation_progress per owner,
-- with the consolidation pacing, the reset epoch and the baseline the last
-- consolidation published (the bytes upstream keeps in the root's .git).
-- Times are unix seconds.
CREATE TABLE memory_stage1_outputs (
	owner                                 text NOT NULL,
	thread_id                             text NOT NULL,
	source_updated_at                     bigint NOT NULL,
	raw_memory                            text NOT NULL,
	rollout_summary                       text NOT NULL,
	rollout_slug                          text,
	generated_at                          bigint NOT NULL,
	usage_count                           bigint,
	last_usage                            bigint,
	selected_for_phase2                   bigint NOT NULL DEFAULT 0,
	selected_for_phase2_source_updated_at bigint,
	PRIMARY KEY (owner, thread_id)
);
CREATE INDEX memory_stage1_outputs_updated ON memory_stage1_outputs (owner, source_updated_at DESC, thread_id DESC);

CREATE TABLE memory_stage1_progress (
	owner     text NOT NULL,
	thread_id text NOT NULL,
	watermark bigint NOT NULL,
	PRIMARY KEY (owner, thread_id)
);

CREATE TABLE memory_consolidation_progress (
	owner             text PRIMARY KEY,
	max_thread_count  bigint NOT NULL DEFAULT 0,
	phase2_not_before bigint NOT NULL DEFAULT 0,
	epoch             bigint NOT NULL DEFAULT 0,
	baseline          text
);

-- A session's memory state: its source id, the mode fixed when memory first
-- met it and its context pinned at its first run (NULL until pinned). A
-- session's last activity is conversation's, read when candidates are.
CREATE TABLE memory_threads (
	owner      text NOT NULL,
	branch     text NOT NULL,
	source     text NOT NULL,
	mode       text NOT NULL,
	delegate   boolean NOT NULL,
	context    text,
	PRIMARY KEY (owner, branch)
);
CREATE UNIQUE INDEX memory_threads_source ON memory_threads (source);

-- How a run uses memory, fixed at its first attempt.
CREATE TABLE memory_runs (
	run        text PRIMARY KEY,
	owner      text NOT NULL,
	use_json   text NOT NULL
);
