-- A run is its root execution now (M59 step 4, D-r4-23): run-time items
-- refer to RunIDs that no longer exist and are dropped with their attempt
-- logs. Destructive by decision; history, usage and memory stay.
DELETE FROM work_attempts WHERE key IN (SELECT id FROM work_items
	WHERE kind LIKE 'run.%' OR kind IN ('tools.await', 'inbox.question-deadline'));
DELETE FROM work_attempts_heads WHERE key IN (SELECT id FROM work_items
	WHERE kind LIKE 'run.%' OR kind IN ('tools.await', 'inbox.question-deadline'));
DELETE FROM work_items WHERE kind LIKE 'run.%' OR kind IN ('tools.await', 'inbox.question-deadline');
