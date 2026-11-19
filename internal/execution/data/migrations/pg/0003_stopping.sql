-- The cancel mark is renamed stopping and is the only one (M59 step 4,
-- D-r4-2): work keeps no cancel flag of its own any more.
UPDATE execution_executions SET state = 'stopping' WHERE state = 'cancel_requested';
