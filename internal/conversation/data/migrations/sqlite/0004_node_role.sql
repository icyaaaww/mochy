-- The role of every committed node, so a branch's history finds its
-- siblings (grouped by role, hidden injections skipped) from the node
-- index without reading other branches' bodies. Rows written before it
-- take the role from their log entry. The default keeps the previous
-- version's inserts, which name no role, working after a rollback.
ALTER TABLE conv_nodes ADD COLUMN role TEXT NOT NULL DEFAULT '';
UPDATE conv_nodes SET role = COALESCE((
	SELECT json_extract(CAST(l.data AS TEXT), '$.role') FROM conv_log l
	WHERE l.key = conv_nodes.branch AND l.seq = conv_nodes.seq
), '');
