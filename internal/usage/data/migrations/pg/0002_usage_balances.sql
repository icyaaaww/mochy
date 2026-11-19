-- The price a request was admitted at, in micro-credits per million
-- tokens of each kind; zero for a channel that charges nothing.
ALTER TABLE usage_records ADD COLUMN price_input bigint NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN price_cached bigint NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN price_cache_write bigint NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN price_output bigint NOT NULL DEFAULT 0;

-- Each owner's balance on a metered channel, in micro-credits: the grant
-- less what the owner's records there were charged.
CREATE TABLE usage_balances (
	owner      text NOT NULL,
	channel_id text NOT NULL,
	balance    bigint NOT NULL,
	PRIMARY KEY (owner, channel_id)
);
