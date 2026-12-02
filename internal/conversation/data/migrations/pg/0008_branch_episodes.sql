-- Per-branch episode summary used by memory extraction and progressive recall.
-- covered_up_to_seq is in branch_id's own physical log coordinate space (0 when
-- only an ancestor summary up to the fork point was inherited).
CREATE TABLE branch_episodes (
	branch_id         text PRIMARY KEY REFERENCES conv_branches(id) ON DELETE CASCADE,
	covered_up_to_seq bigint NOT NULL,
	summary_text      text NOT NULL,
	updated_at        timestamptz NOT NULL
);
