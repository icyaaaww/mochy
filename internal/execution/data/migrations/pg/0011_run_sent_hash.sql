-- The hash of the client request before inline images were stored;
-- request_hash keeps the stored-message hash that the previous release reads.
ALTER TABLE execution_runs ADD COLUMN sent_request_hash bytea NOT NULL DEFAULT '\x';
