-- Work keeps no business cancel (M59 step 4, D-r4-2, D-r4-23): the stop
-- lives on the execution row only. An item still flagged is woken once,
-- so its next attempt reads the stopping execution and ends; then the
-- flag goes.
UPDATE work_items SET state = 1, due = CAST(unixepoch('subsec') * 1000000 AS INTEGER),
	wait_gen = wait_gen + 1, version = version + 1
	WHERE cancel_requested AND state IN (1, 3);
ALTER TABLE work_items DROP COLUMN cancel_requested;
ALTER TABLE work_items DROP COLUMN cancel_reason;
