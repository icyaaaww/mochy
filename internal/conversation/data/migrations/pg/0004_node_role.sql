-- The role of every committed node, so a branch's history finds its
-- siblings (grouped by role, hidden injections skipped) from the node
-- index without reading other branches' bodies. Rows written before it
-- take the role from their log entry. PG's json operators refuse a body
-- holding the escape of U+0000, so each one is rewritten to the escape of
-- U+FFFD first: the backslashes before it keep their parity, the text
-- stays JSON, and the role, which has no backslash, is as written. The
-- default keeps the previous version's inserts, which name no role,
-- working after a rollback.
ALTER TABLE conv_nodes ADD COLUMN role text NOT NULL DEFAULT '';
UPDATE conv_nodes SET role = COALESCE(replace(convert_from(l.data, 'UTF8'), '\u0000', '\ufffd')::json ->> 'role', '')
FROM conv_log l WHERE l.key = conv_nodes.branch AND l.seq = conv_nodes.seq;
