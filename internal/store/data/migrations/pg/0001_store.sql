CREATE TABLE store_leases (
	key        text PRIMARY KEY,
	holder     text NOT NULL,
	gen        bigint NOT NULL,
	expires_at timestamptz NOT NULL,
	released   boolean NOT NULL
);

-- epoch is epoch_base + the xid8 of the writing Tx.
CREATE TABLE store_facts (
	epoch bigint NOT NULL,
	id    bigserial NOT NULL,
	topic text NOT NULL,
	key   text NOT NULL,
	data  bytea,
	at    timestamptz NOT NULL,
	PRIMARY KEY (epoch, id)
);

CREATE TABLE store_meta (
	id          integer PRIMARY KEY CHECK (id = 1),
	epoch_base  bigint NOT NULL,
	prune_epoch bigint NOT NULL,
	prune_id    bigint NOT NULL
);

INSERT INTO store_meta (id, epoch_base, prune_epoch, prune_id) VALUES (1, 0, 0, 0);
