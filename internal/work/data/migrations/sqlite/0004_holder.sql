-- Takeover candidates are Running items whose holder is not alive (M59
-- step 2, D-r2-7): holder is written only in the claim Tx and indexed with
-- state; the lease expiry mirror goes.
DROP INDEX work_items_lease_due;
ALTER TABLE work_items DROP COLUMN lease_due;
CREATE INDEX work_items_holder ON work_items (state, holder);
