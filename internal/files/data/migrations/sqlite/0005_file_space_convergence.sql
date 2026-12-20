-- Single-entity file identity, conversation references, session upload folders,
-- and rollback guards for shared/referenced blobs.

ALTER TABLE files_entries ADD COLUMN file_id TEXT NOT NULL DEFAULT '';
ALTER TABLE files_entries ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE files_entries ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE files_spaces ADD COLUMN default_folders_seeded INTEGER NOT NULL DEFAULT 0;

-- Deterministic backfill for pre-existing entries.
UPDATE files_entries
   SET file_id = 'f_leg_' || printf('%016x', rowid)
 WHERE file_id = '';

CREATE UNIQUE INDEX files_entries_file_id
    ON files_entries (owner, file_id)
    WHERE file_id <> '';
CREATE INDEX files_entries_object_id
    ON files_entries (owner, object_id);

-- Mint fresh 128-bit random file_ids for rows inserted during an emergency
-- rollback to a previous release that does not supply file_id.
CREATE TRIGGER files_entries_default_file_id
    AFTER INSERT ON files_entries
    FOR EACH ROW
    WHEN NEW.file_id = ''
BEGIN
    UPDATE files_entries
       SET file_id = 'f_rb_' || lower(hex(randomblob(16)))
     WHERE rowid = NEW.rowid;
END;

CREATE TABLE files_session_folders (
    owner       TEXT NOT NULL,
    tree_id     TEXT NOT NULL,
    folder_path TEXT NOT NULL,
    user_moved  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (owner, tree_id)
);
CREATE UNIQUE INDEX files_session_folders_path
    ON files_session_folders (owner, folder_path);

CREATE TABLE files_references (
    owner      TEXT NOT NULL,
    object_id  TEXT NOT NULL,
    file_id    TEXT NOT NULL DEFAULT '',
    ref_kind   TEXT NOT NULL,
    ref_scope  TEXT NOT NULL,
    branch_id  TEXT NOT NULL,
    node_id    TEXT NOT NULL,
    ref_id     TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    revoked_at INTEGER,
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
    name         TEXT PRIMARY KEY,
    cursor       TEXT NOT NULL DEFAULT '',
    completed_at INTEGER
);

-- Rollback guard: preserve state and version when an older binary tries to
-- release an object still referenced by active chat references or multiple
-- space entries. Unshared unreferenced entries release normally.
CREATE TRIGGER files_objects_guard_shared_release
    AFTER UPDATE OF state ON files_objects
    FOR EACH ROW
    WHEN NEW.state = 'released' AND OLD.state IN ('committed', 'bound') AND (
        EXISTS (SELECT 1 FROM files_references WHERE owner = NEW.owner AND object_id = NEW.id AND revoked_at IS NULL)
        OR (SELECT COUNT(*) FROM files_entries WHERE owner = NEW.owner AND object_id = NEW.id) > 1
    )
BEGIN
    UPDATE files_objects
       SET state = OLD.state, version = OLD.version
     WHERE owner = NEW.owner AND id = NEW.id;
END;
