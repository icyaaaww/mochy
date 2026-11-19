-- Keys carry no expiry (M59 step 2, D-r2-1): an empty holder is released,
-- and whether a holder is alive is the liveness row of its process.
UPDATE store_leases SET holder = '' WHERE released;
ALTER TABLE store_leases DROP COLUMN released;
ALTER TABLE store_leases DROP COLUMN expires_at;
CREATE INDEX store_leases_holder ON store_leases (holder);
CREATE TABLE store_processes (
	holder     text PRIMARY KEY,
	expires_at timestamptz NOT NULL
);
