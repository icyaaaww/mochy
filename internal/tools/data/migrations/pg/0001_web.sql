-- Each owner's web search and fetch choice: method is auto, model or
-- provider; model is the client key of the model chosen to search ('' for
-- the conversation's); provider the hosted search provider chosen ('' for
-- none); fetch_method is auto, direct or provider, fetch_provider the
-- hosted fetch provider chosen ('' for none). No row: the owner never
-- chose, which is auto for both.
CREATE TABLE web_settings (
	owner          text PRIMARY KEY,
	method         text NOT NULL,
	model          text NOT NULL,
	provider       text NOT NULL,
	fetch_method   text NOT NULL,
	fetch_provider text NOT NULL
);

-- Each owner's key for a hosted web provider, one per provider whether it
-- searches, fetches or both, sealed under the web-cred subkey of the root
-- key whose id is key_id.
CREATE TABLE web_keys (
	owner    text NOT NULL,
	provider text NOT NULL,
	sealed   bytea NOT NULL,
	key_id   text NOT NULL,
	PRIMARY KEY (owner, provider)
);
