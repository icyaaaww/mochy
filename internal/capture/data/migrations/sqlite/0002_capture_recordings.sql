-- capture_recordings is the index of the stored recordings: one row per
-- recording, written whole by id; its events are one bundle at blob_key.
-- incomplete is a JSON array of reasons.
CREATE TABLE capture_recordings (
	id          TEXT PRIMARY KEY,
	source      TEXT NOT NULL,
	owner       TEXT NOT NULL,
	thread_id   TEXT NOT NULL,
	run_id      TEXT NOT NULL,
	started_at  INTEGER NOT NULL,
	duration_ms INTEGER NOT NULL,
	title       TEXT NOT NULL,
	preview     TEXT NOT NULL,
	model       TEXT NOT NULL,
	has_error   INTEGER NOT NULL,
	incomplete  TEXT NOT NULL,
	event_count INTEGER NOT NULL,
	bytes       INTEGER NOT NULL,
	blob_key    TEXT NOT NULL,
	name        TEXT NOT NULL DEFAULT '',
	notes       TEXT NOT NULL DEFAULT '',
	regression  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX capture_recordings_started ON capture_recordings (started_at DESC, id);
CREATE INDEX capture_recordings_run ON capture_recordings (owner, run_id);
