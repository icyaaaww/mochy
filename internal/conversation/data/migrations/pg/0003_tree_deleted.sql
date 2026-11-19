-- A deleted tree is kept (the old delete was recoverable); deleted_at
-- marks it and its import key is freed for a later import.
ALTER TABLE conv_trees ADD COLUMN deleted_at timestamptz;
