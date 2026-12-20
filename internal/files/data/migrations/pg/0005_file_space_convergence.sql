-- Single-entity file identity, conversation references, session upload folders,
-- and rollback guards for shared/referenced blobs.

ALTER TABLE files_entries ADD COLUMN file_id text NOT NULL DEFAULT '';
ALTER TABLE files_entries ADD COLUMN version bigint NOT NULL DEFAULT 1;
ALTER TABLE files_entries ADD COLUMN created_at bigint NOT NULL DEFAULT 0;
ALTER TABLE files_spaces ADD COLUMN default_folders_seeded integer NOT NULL DEFAULT 0;

-- Deterministic NUL-free backfill for pre-existing entries.
UPDATE files_entries
   SET file_id = 'f_leg_' || md5(length(owner)::text || ':' || owner || path)
 WHERE file_id = '';

CREATE UNIQUE INDEX files_entries_file_id
    ON files_entries (owner, file_id)
    WHERE file_id <> '';
CREATE INDEX files_entries_object_id
    ON files_entries (owner, object_id);

-- Mint fresh 128-bit random file_ids for rows inserted during an emergency
-- rollback to a previous release that does not supply file_id.
CREATE OR REPLACE FUNCTION files_entries_default_file_id() RETURNS trigger AS $$
BEGIN
    IF NEW.file_id = '' THEN
        NEW.file_id := 'f_rb_' || replace(gen_random_uuid()::text, '-', '');
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER files_entries_default_file_id
    BEFORE INSERT ON files_entries
    FOR EACH ROW
    EXECUTE FUNCTION files_entries_default_file_id();

CREATE TABLE files_session_folders (
    owner       text NOT NULL,
    tree_id     text NOT NULL,
    folder_path text COLLATE "C" NOT NULL,
    user_moved  boolean NOT NULL DEFAULT false,
    created_at  bigint NOT NULL,
    PRIMARY KEY (owner, tree_id)
);
CREATE UNIQUE INDEX files_session_folders_path
    ON files_session_folders (owner, folder_path);

CREATE TABLE files_references (
    owner      text NOT NULL,
    object_id  text NOT NULL,
    file_id    text NOT NULL DEFAULT '',
    ref_kind   text NOT NULL,
    ref_scope  text NOT NULL,
    branch_id  text NOT NULL,
    node_id    text NOT NULL,
    ref_id     text NOT NULL,
    created_at bigint NOT NULL,
    revoked_at bigint,
    PRIMARY KEY (owner, object_id, ref_kind, ref_id)
);
CREATE INDEX files_references_file
    ON files_references (owner, file_id, ref_kind)
    WHERE file_id <> '' AND revoked_at IS NULL;
CREATE INDEX files_references_object_active
    ON files_references (owner, object_id)
    WHERE revoked_at IS NULL;
CREATE INDEX files_references_node
    ON files_references (owner, ref_kind, branch_id, node_id);
CREATE INDEX files_references_scope
    ON files_references (owner, ref_kind, ref_scope);

CREATE TABLE files_backfill_state (
    name         text PRIMARY KEY,
    cursor       text NOT NULL DEFAULT '',
    completed_at bigint
);

-- Rollback guard: preserve state and version when an older binary tries to
-- release an object still referenced by active chat references or multiple
-- space entries. Unshared unreferenced entries release normally.
CREATE OR REPLACE FUNCTION files_objects_guard_shared_release() RETURNS trigger AS $$
BEGIN
    IF NEW.state = 'released' AND OLD.state IN ('committed', 'bound') AND (
        EXISTS (SELECT 1 FROM files_references WHERE owner = NEW.owner AND object_id = NEW.id AND revoked_at IS NULL)
        OR (SELECT COUNT(*) FROM files_entries WHERE owner = NEW.owner AND object_id = NEW.id) > 1
    ) THEN
        NEW.state := OLD.state;
        NEW.version := OLD.version;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER files_objects_guard_shared_release
    BEFORE UPDATE OF state ON files_objects
    FOR EACH ROW
    EXECUTE FUNCTION files_objects_guard_shared_release();
