-- Each owner's web search and fetch choice: method is auto, model or
-- provider; model is the client key of the model chosen to search ('' for
-- the conversation's); provider the hosted search provider chosen ('' for
-- none); fetch_method is auto, direct or provider, fetch_provider the
-- hosted fetch provider chosen ('' for none). No row: the owner never
-- chose, which is auto for both.
CREATE TABLE web_settings (
	owner          TEXT PRIMARY KEY,
	method         TEXT NOT NULL,
	model          TEXT NOT NULL,
	provider       TEXT NOT NULL,
	fetch_method   TEXT NOT NULL,
	fetch_provider TEXT NOT NULL
);

-- Each owner's key for a hosted web provider, one per provider whether it
-- searches, fetches or both, sealed under the web-cred subkey of the root
-- key whose id is key_id.
CREATE TABLE web_keys (
	owner    TEXT NOT NULL,
	provider TEXT NOT NULL,
	sealed   BLOB NOT NULL,
	key_id   TEXT NOT NULL,
	PRIMARY KEY (owner, provider)
);
