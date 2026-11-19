-- The memory pipeline's state, upstream's state database (state/memory_migrations
-- 0001 and 0002) per owner. memory_stage1_outputs is upstream's stage1_outputs
-- column for column; memory_stage1_progress keeps the one fact of upstream's
-- jobs table that outlives a job, the watermark a session was last processed at;
-- memory_consolidation_progress is upstream's consolidation_progress per owner,
-- with the consolidation pacing, the reset epoch and the baseline the last
-- consolidation published (the bytes upstream keeps in the root's .git).
-- Times are unix seconds.
CREATE TABLE memory_stage1_outputs (
	owner                                 TEXT NOT NULL,
	thread_id                             TEXT NOT NULL,
	source_updated_at                     INTEGER NOT NULL,
	raw_memory                            TEXT NOT NULL,
	rollout_summary                       TEXT NOT NULL,
	rollout_slug                          TEXT,
	generated_at                          INTEGER NOT NULL,
	usage_count                           INTEGER,
	last_usage                            INTEGER,
	selected_for_phase2                   INTEGER NOT NULL DEFAULT 0,
	selected_for_phase2_source_updated_at INTEGER,
	PRIMARY KEY (owner, thread_id)
);
CREATE INDEX memory_stage1_outputs_updated ON memory_stage1_outputs (owner, source_updated_at DESC, thread_id DESC);

CREATE TABLE memory_stage1_progress (
	owner     TEXT NOT NULL,
	thread_id TEXT NOT NULL,
	watermark INTEGER NOT NULL,
	PRIMARY KEY (owner, thread_id)
);

CREATE TABLE memory_consolidation_progress (
	owner             TEXT PRIMARY KEY,
	max_thread_count  INTEGER NOT NULL DEFAULT 0,
	phase2_not_before INTEGER NOT NULL DEFAULT 0,
	epoch             INTEGER NOT NULL DEFAULT 0,
	baseline          TEXT
);

-- A session's memory state: its source id, the mode fixed when memory first
-- met it and its context pinned at its first run (NULL until pinned). A
-- session's last activity is conversation's, read when candidates are.
CREATE TABLE memory_threads (
	owner      TEXT NOT NULL,
	branch     TEXT NOT NULL,
	source     TEXT NOT NULL,
	mode       TEXT NOT NULL,
	delegate   INTEGER NOT NULL,
	context    TEXT,
	PRIMARY KEY (owner, branch)
);
CREATE UNIQUE INDEX memory_threads_source ON memory_threads (source);

-- How a run uses memory, fixed at its first attempt.
CREATE TABLE memory_runs (
	run        TEXT PRIMARY KEY,
	owner      TEXT NOT NULL,
	use_json   TEXT NOT NULL
);
