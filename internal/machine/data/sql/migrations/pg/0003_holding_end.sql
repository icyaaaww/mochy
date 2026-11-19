-- Who holds a machine's connection is its holder key machine/<id> and the
-- holder's liveness row; machine_holders is no longer read (D-a37-1). The
-- one fact the key does not keep is when a holding ended, which Grace runs
-- from: the epoch of the last holding whose end is recorded, and when.
-- Written on its own, never by saving the machine.
ALTER TABLE machine_machines ADD COLUMN ended_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE machine_machines ADD COLUMN ended_at timestamptz;

-- A holder already offline or revoked ended long ago: its end is recorded
-- with no moment, so it reads Offline at once. One in Grace is left
-- unrecorded and the first sweep records it; its Grace restarts then.
UPDATE machine_machines SET ended_epoch = (SELECT h.epoch FROM machine_holders h WHERE h.machine_id = machine_machines.id)
WHERE id IN (SELECT machine_id FROM machine_holders WHERE state IN (1, 4) AND epoch > 0);
