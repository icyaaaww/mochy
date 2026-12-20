-- world_id pins sandbox monitors to environment_worlds.id; world_incarnation
-- records the container handle incarnation observed when a stream monitor
-- started so resume detects recreated containers before calling Start.
ALTER TABLE monitors ADD COLUMN world_id TEXT NOT NULL DEFAULT '';
ALTER TABLE monitors ADD COLUMN world_incarnation TEXT NOT NULL DEFAULT '';

CREATE INDEX monitors_world_id ON monitors (world_id) WHERE world_id <> '';
