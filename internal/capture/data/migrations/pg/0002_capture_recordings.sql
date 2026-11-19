-- capture_recordings is the index of the stored recordings: one row per
-- recording, written whole by id; its events are one bundle at blob_key.
-- incomplete is a JSON array of reasons.
CREATE TABLE capture_recordings (
	id          text PRIMARY KEY,
	source      text NOT NULL,
	owner       text NOT NULL,
	thread_id   text NOT NULL,
	run_id      text NOT NULL,
	started_at  timestamptz NOT NULL,
	duration_ms bigint NOT NULL,
	title       text NOT NULL,
	preview     text NOT NULL,
	model       text NOT NULL,
	has_error   boolean NOT NULL,
	incomplete  text NOT NULL,
	event_count bigint NOT NULL,
	bytes       bigint NOT NULL,
	blob_key    text NOT NULL,
	name        text NOT NULL DEFAULT '',
	notes       text NOT NULL DEFAULT '',
	regression  boolean NOT NULL DEFAULT false
);

CREATE INDEX capture_recordings_started ON capture_recordings (started_at DESC, id);
CREATE INDEX capture_recordings_run ON capture_recordings (owner, run_id);
