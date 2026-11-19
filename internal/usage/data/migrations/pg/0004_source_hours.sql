-- Limit public count corrections to the requested run, tree or UTC hour.
CREATE INDEX usage_source_run ON usage_records (owner, run_id) WHERE logical_id <> '';
CREATE INDEX usage_source_root ON usage_records (owner, root_run_id) WHERE logical_id <> '';
CREATE INDEX usage_source_tree ON usage_records (owner, tree_id) WHERE logical_id <> '';
CREATE INDEX usage_source_hour ON usage_records (owner, ((date_trunc('hour', started_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'))) WHERE logical_id <> '';

-- Replace the physical request counts with the final outcome at the first attempt's hour.
-- Tokens stay in the physical hour in which they were metered.
CREATE VIEW usage_source_hour_counts AS
SELECT owner, (date_trunc('hour', started_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC') AS hour, catalog_model_id, channel_id, status, -1 AS delta
FROM usage_records WHERE logical_id <> ''
UNION ALL
SELECT h.owner, (date_trunc('hour', h.started_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC') AS hour, h.catalog_model_id, h.channel_id,
       (SELECT last.status FROM usage_records last
        WHERE last.logical_id <> '' AND last.owner=h.owner AND last.logical_id=h.logical_id
        ORDER BY last.source_attempt DESC LIMIT 1), 1
FROM usage_records h
WHERE h.logical_id <> '' AND NOT EXISTS (
    SELECT 1 FROM usage_records prior
    WHERE prior.logical_id <> '' AND prior.owner=h.owner AND prior.logical_id=h.logical_id AND prior.source_attempt<h.source_attempt
);
