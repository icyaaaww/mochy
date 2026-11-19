-- No absolute deadline: away_from is where the away clock starts, moved to
-- the load time by a process that loads the question; engaged is sticky.
-- wire_call is the model's call id the client addresses the question by.
ALTER TABLE inbox_questions RENAME COLUMN deadline TO away_from;
ALTER TABLE inbox_questions ADD COLUMN engaged integer NOT NULL DEFAULT 0;
ALTER TABLE inbox_questions ADD COLUMN wire_call text NOT NULL DEFAULT '';
CREATE INDEX inbox_questions_wire_call ON inbox_questions (wire_call);
CREATE INDEX inbox_questions_pending ON inbox_questions (outcome_kind, asked_at);

-- One lease per client of a root run; seq orders one client's reports.
DROP TABLE inbox_presence;
CREATE TABLE inbox_presence (
	owner      text NOT NULL,
	root_run   text NOT NULL,
	client     text NOT NULL,
	seq        bigint NOT NULL,
	expires_at timestamptz NOT NULL,
	PRIMARY KEY (owner, root_run, client)
);
CREATE INDEX inbox_presence_expires ON inbox_presence (expires_at);
