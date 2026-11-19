-- What the cloud space pages show besides the path: when a path last took
-- an object (unix milliseconds, 0 for a row written before it was kept),
-- the MD5 the old frontend's upload plan compares (hex, '' when not
-- known), and the folders a user made that hold nothing yet.
ALTER TABLE files_entries ADD COLUMN modified_at bigint NOT NULL DEFAULT 0;
ALTER TABLE files_entries ADD COLUMN md5 text NOT NULL DEFAULT '';
ALTER TABLE files_objects ADD COLUMN md5 text NOT NULL DEFAULT '';

CREATE TABLE files_folders (
	owner text NOT NULL,
	path  text COLLATE "C" NOT NULL,
	PRIMARY KEY (owner, path)
);
