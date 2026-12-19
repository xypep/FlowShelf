-- Versions. The files of an entry belong to a version of it; the newest
-- version is the current one. A version has a name ("v2.3") and says what
-- changed. An entry either keeps its older versions or only the newest.
ALTER TABLE entries ADD COLUMN keep_versions BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE entry_versions (
    id         INTEGER PRIMARY KEY,
    entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    -- Unique within the entry, compared without regard to case.
    label      TEXT NOT NULL COLLATE NOCASE CHECK (label <> ''),
    changelog  TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (entry_id, label)
);

-- The version created last is the current one.
CREATE INDEX entry_versions_entry ON entry_versions(entry_id, id DESC);

-- What an entry holds so far becomes its first version.
INSERT INTO entry_versions (entry_id, label, changelog, created_at)
SELECT entry_id, 'v1', '', MIN(created_at) FROM entry_files GROUP BY entry_id;

-- A file name is now unique within its version, not within the entry: the
-- next version usually carries a file of the same name. SQLite cannot
-- change a constraint, so the table is rebuilt. Dropping the old table
-- fires no triggers; the reference counts of the content stay as they are.
CREATE TABLE entry_files_rebuilt (
    id           INTEGER PRIMARY KEY,
    entry_id     INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    version_id   INTEGER NOT NULL REFERENCES entry_versions(id) ON DELETE CASCADE,
    blob_hash    TEXT NOT NULL REFERENCES blobs(hash) ON DELETE RESTRICT,
    -- Display and download name; unique within the version.
    name         TEXT NOT NULL,
    size         INTEGER NOT NULL CHECK (size >= 0),
    -- Detected from the content, never taken from the uploader.
    content_type TEXT NOT NULL,
    position     INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    downloads    INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0),
    UNIQUE (version_id, name)
);

INSERT INTO entry_files_rebuilt (id, entry_id, version_id, blob_hash, name, size, content_type, position, created_at, downloads)
SELECT f.id, f.entry_id, v.id, f.blob_hash, f.name, f.size, f.content_type, f.position, f.created_at, f.downloads
FROM entry_files f
JOIN entry_versions v ON v.entry_id = f.entry_id;

DROP TABLE entry_files;
ALTER TABLE entry_files_rebuilt RENAME TO entry_files;

CREATE INDEX entry_files_entry ON entry_files(entry_id, position, id);
CREATE INDEX entry_files_version ON entry_files(version_id, position, id);
CREATE INDEX entry_files_blob ON entry_files(blob_hash);

-- Reference counting as before (see migration 0011).
CREATE TRIGGER entry_files_ref AFTER INSERT ON entry_files
BEGIN
    UPDATE blobs SET refs = refs + 1, unreferenced_since = NULL WHERE hash = NEW.blob_hash;
END;

CREATE TRIGGER entry_files_unref AFTER DELETE ON entry_files
BEGIN
    UPDATE blobs
    SET refs = refs - 1,
        unreferenced_since = CASE WHEN refs = 1 THEN CAST(strftime('%s', 'now') AS INTEGER) ELSE NULL END
    WHERE hash = OLD.blob_hash;
END;

CREATE TRIGGER entry_files_keep_content BEFORE UPDATE OF blob_hash ON entry_files
BEGIN
    SELECT RAISE(ABORT, 'the content of a file cannot be exchanged');
END;

-- A file names its entry twice: directly, for the rights check of a
-- download, and through its version. Both must agree.
CREATE TRIGGER entry_files_same_entry BEFORE INSERT ON entry_files
WHEN (SELECT entry_id FROM entry_versions WHERE id = NEW.version_id) IS NOT NEW.entry_id
BEGIN
    SELECT RAISE(ABORT, 'a file must belong to a version of its own entry');
END;
