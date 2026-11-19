-- A named attachment (an upload through the server) is stored under its
-- own key; an ID-keyed object leaves it NULL.
ALTER TABLE files_objects ADD COLUMN blob_key TEXT;
CREATE UNIQUE INDEX files_objects_blob_key ON files_objects (owner, blob_key);
