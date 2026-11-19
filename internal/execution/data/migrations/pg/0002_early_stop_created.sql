-- When an early stop was recorded, by the DB clock; Purge drops it an
-- hour later (old run_cancellations.created_at).
ALTER TABLE execution_early_stops ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX execution_early_stops_created ON execution_early_stops (created_at);
