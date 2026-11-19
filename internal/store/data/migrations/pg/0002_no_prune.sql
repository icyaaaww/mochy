-- Facts are no longer pruned (M59, D-r1-1): the prune mark goes.
ALTER TABLE store_meta DROP COLUMN prune_epoch;
ALTER TABLE store_meta DROP COLUMN prune_id;
