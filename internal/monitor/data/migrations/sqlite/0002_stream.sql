-- stream_offset is a stream monitor's cursor: the byte offset of its
-- command's output up to which its lines were delivered or skipped. It
-- moves only by a CAS in the commit that delivers them. A clock monitor
-- keeps 0. A stream has no next tick and may have no expiry: its next_at,
-- and its expires_at when none was given, hold the zero time.
ALTER TABLE monitors ADD COLUMN stream_offset INTEGER NOT NULL DEFAULT 0;
