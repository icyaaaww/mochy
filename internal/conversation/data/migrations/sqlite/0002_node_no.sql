-- The global message number of every committed node, the old numeric
-- message id: allocated from conv_node_seq at commit, never reused. Rows
-- written before it are numbered in write order.
CREATE TABLE conv_node_seq (
	id   INTEGER PRIMARY KEY CHECK (id = 1),
	last INTEGER NOT NULL
);
ALTER TABLE conv_nodes ADD COLUMN num INTEGER NOT NULL DEFAULT 0;
UPDATE conv_nodes SET num = (
	SELECT o.n FROM (
		SELECT n.id, row_number() OVER (ORDER BY l.at, n.branch, n.seq) AS n
		FROM conv_nodes n LEFT JOIN conv_log l ON l.key = n.branch AND l.seq = n.seq
	) o WHERE o.id = conv_nodes.id
);
INSERT INTO conv_node_seq (id, last) SELECT 1, COALESCE(MAX(num), 0) FROM conv_nodes;
CREATE UNIQUE INDEX conv_nodes_num ON conv_nodes (num);
CREATE INDEX conv_nodes_branch_seq ON conv_nodes (branch, seq);
