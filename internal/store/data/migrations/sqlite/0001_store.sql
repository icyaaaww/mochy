CREATE TABLE store_leases (
	key        TEXT PRIMARY KEY,
	holder     TEXT NOT NULL,
	gen        INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	released   INTEGER NOT NULL
);

-- AUTOINCREMENT never reuses an id, so a position is never handed out twice.
CREATE TABLE store_facts (
	id    INTEGER PRIMARY KEY AUTOINCREMENT,
	epoch INTEGER NOT NULL DEFAULT 0,
	topic TEXT NOT NULL,
	key   TEXT NOT NULL,
	data  BLOB,
	at    INTEGER NOT NULL
);

CREATE INDEX store_facts_pos ON store_facts (epoch, id);

CREATE TABLE store_meta (
	id          INTEGER PRIMARY KEY CHECK (id = 1),
	epoch_base  INTEGER NOT NULL,
	prune_epoch INTEGER NOT NULL,
	prune_id    INTEGER NOT NULL
);

INSERT INTO store_meta (id, epoch_base, prune_epoch, prune_id) VALUES (1, 0, 0, 0);
