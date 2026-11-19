ALTER TABLE usage_records ADD COLUMN logical_id text NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN source_id text NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN source_model text NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN source_attempt bigint NOT NULL DEFAULT 0;
CREATE INDEX usage_logical_requests ON usage_records (owner,logical_id,source_attempt) WHERE logical_id <> '';

-- Operator diagnostics contain metering and source identity only.
CREATE VIEW usage_source_attempts AS
SELECT owner, logical_id, source_attempt, request_id, channel_id, source_id, source_model,
       started_at, ended_at, status, input, output, cached_input, cache_write, reasoning
FROM usage_records WHERE logical_id <> '';

-- Public rollups subtract attempts superseded inside a single channel call.
-- Tokens remain in their original rollups at the price of the public channel.
CREATE VIEW usage_prior_source_attempts AS
SELECT owner, catalog_model_id, tree_id, channel_id, run_id, root_run_id,
       started_at - ((started_at % 3600000000 + 3600000000) % 3600000000) AS hour,
       CASE WHEN status='open' THEN -1 ELSE 0 END AS n_open,
       CASE WHEN status='interrupted' THEN -1 ELSE 0 END AS n_interrupted,
       CASE WHEN status='completed' THEN -1 ELSE 0 END AS n_completed,
       CASE WHEN status='failed' THEN -1 ELSE 0 END AS n_failed,
       CASE WHEN status='cancelled' THEN -1 ELSE 0 END AS n_cancelled,
       0 AS input, 0 AS cached_input, 0 AS cache_write, 0 AS output, 0 AS reasoning
FROM usage_records a
WHERE a.logical_id <> '' AND EXISTS (
    SELECT 1 FROM usage_records b
    WHERE b.logical_id<>'' AND b.owner=a.owner AND b.logical_id=a.logical_id AND b.source_attempt>a.source_attempt
);
