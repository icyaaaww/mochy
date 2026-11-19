-- The engaged window frozen at Ask (old ask_user.engaged_timeout_seconds);
-- 0 is the default 30 minutes, which every earlier question had.
ALTER TABLE inbox_questions ADD COLUMN engaged_timeout INTEGER NOT NULL DEFAULT 0;
