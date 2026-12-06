-- time_zone is the IANA name of the user's time zone, '' when the user
-- has none; the browser reports it.
ALTER TABLE identity_accounts ADD COLUMN time_zone TEXT NOT NULL DEFAULT '';
