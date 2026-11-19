-- The global message number of every committed node, the old numeric
-- message id: allocated from conv_node_seq at commit, never reused. Rows
-- written before it are numbered in write order.
CREATE SEQUENCE conv_node_seq;
ALTER TABLE conv_nodes ADD COLUMN num bigint;
UPDATE conv_nodes SET num = o.n FROM (
	SELECT n.id, row_number() OVER (ORDER BY l.at, n.branch, n.seq) AS n
	FROM conv_nodes n LEFT JOIN conv_log l ON l.key = n.branch AND l.seq = n.seq
) o WHERE conv_nodes.id = o.id;
SELECT setval('conv_node_seq', (SELECT COALESCE(MAX(num), 0) + 1 FROM conv_nodes), false);
ALTER TABLE conv_nodes ALTER COLUMN num SET NOT NULL;
CREATE UNIQUE INDEX conv_nodes_num ON conv_nodes (num);
CREATE INDEX conv_nodes_branch_seq ON conv_nodes (branch, seq);
