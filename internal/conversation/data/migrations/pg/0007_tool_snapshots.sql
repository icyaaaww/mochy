-- Content-addressed immutable tool declarations referenced by ContextEpoch
-- and ContextDelta nodes, deduplicated by canonical sha256 hash.
CREATE TABLE conv_tool_snapshots (
	hash           text PRIMARY KEY,
	name           text NOT NULL,
	description    text NOT NULL,
	params_json    text NOT NULL,
	compat_version integer NOT NULL,
	created_at     timestamptz NOT NULL
);
