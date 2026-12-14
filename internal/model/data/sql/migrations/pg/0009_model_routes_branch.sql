-- Purging a branch deletes its chain by branch id alone.
CREATE INDEX model_routes_branch ON model_routes (branch_id);
