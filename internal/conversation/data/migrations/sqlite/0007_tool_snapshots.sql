-- Content-addressed immutable tool declarations referenced by ContextEpoch
-- and ContextDelta nodes, deduplicated by canonical sha256 hash.
CREATE TABLE conv_tool_snapshots (
	hash           TEXT PRIMARY KEY,
	name           TEXT NOT NULL,
	description    TEXT NOT NULL,
	params_json    TEXT NOT NULL,
	compat_version INTEGER NOT NULL,
	created_at     INTEGER NOT NULL
);
