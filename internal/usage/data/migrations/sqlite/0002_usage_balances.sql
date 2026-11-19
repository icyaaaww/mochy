-- The price a request was admitted at, in micro-credits per million
-- tokens of each kind; zero for a channel that charges nothing.
ALTER TABLE usage_records ADD COLUMN price_input INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN price_cached INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN price_cache_write INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN price_output INTEGER NOT NULL DEFAULT 0;

-- Each owner's balance on a metered channel, in micro-credits: the grant
-- less what the owner's records there were charged.
CREATE TABLE usage_balances (
	owner      TEXT NOT NULL,
	channel_id TEXT NOT NULL,
	balance    INTEGER NOT NULL,
	PRIMARY KEY (owner, channel_id)
);
