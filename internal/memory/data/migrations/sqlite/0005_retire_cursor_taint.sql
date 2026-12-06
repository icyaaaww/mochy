-- Convert legacy disabled threads and their inherited forks from tainted to closed
-- before runtime queries stop consulting memory_cursors.tainted.
-- Leave memory_cursors.tainted untouched and keep memory_cursors_due for lossless N-1 rollback.
WITH RECURSIVE gated(owner, branch) AS (
	SELECT owner, branch FROM memory_threads WHERE mode = 'disabled'
	UNION
	SELECT c.owner, c.branch_id FROM memory_cursors c
	JOIN gated g ON c.owner = g.owner AND c.inherited_parent_branch = g.branch
)
UPDATE memory_cursors SET closed = 1, due_at = NULL
WHERE tainted <> 0 AND EXISTS (
	SELECT 1 FROM gated g
	WHERE g.owner = memory_cursors.owner AND g.branch = memory_cursors.branch_id
);

CREATE INDEX memory_cursors_due_active ON memory_cursors (owner, scope_id, due_at)
	WHERE due_at IS NOT NULL AND closed = 0;
