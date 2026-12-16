-- Files of entries, and uploads on their way in.
--
-- An upload arrives in pieces (resumable). Once complete, its content is
-- in the content store and the upload waits ("staged") until the entry
-- form that started it is saved; then it becomes a file of the entry.
-- Both tables point to content; triggers keep blobs.refs right, also when
-- rows vanish through a cascade (entry or account deleted).

CREATE TABLE uploads (
    -- Random and unguessable; still only its owner may use it.
    id           TEXT PRIMARY KEY CHECK (length(id) = 32),
    owner_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filename     TEXT NOT NULL,
    -- Declared total size and how much of it has arrived.
    size         INTEGER NOT NULL CHECK (size >= 0),
    received     INTEGER NOT NULL DEFAULT 0 CHECK (received >= 0 AND received <= size),
    -- SHA-256 state after `received` bytes, so a resumed upload is hashed
    -- without reading the file again. NULL before the first byte.
    hash_state   BLOB,
    -- Set when the upload is complete and its content is stored.
    blob_hash    TEXT REFERENCES blobs(hash) ON DELETE RESTRICT,
    content_type TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    -- Last activity; uploads idle for too long are removed.
    updated_at   INTEGER NOT NULL,
    CHECK (blob_hash IS NULL OR received = size)
) WITHOUT ROWID;

CREATE INDEX uploads_owner ON uploads(owner_id);
CREATE INDEX uploads_idle ON uploads(updated_at);

CREATE TABLE entry_files (
    id           INTEGER PRIMARY KEY,
    entry_id     INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    blob_hash    TEXT NOT NULL REFERENCES blobs(hash) ON DELETE RESTRICT,
    -- Display and download name; unique within the entry.
    name         TEXT NOT NULL,
    size         INTEGER NOT NULL CHECK (size >= 0),
    -- Detected from the content, never taken from the uploader.
    content_type TEXT NOT NULL,
    position     INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    UNIQUE (entry_id, name)
);

CREATE INDEX entry_files_entry ON entry_files(entry_id, position, id);
CREATE INDEX entry_files_blob ON entry_files(blob_hash);

-- Reference counting. A row pointing to content counts as one reference.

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

CREATE TRIGGER uploads_ref AFTER UPDATE OF blob_hash ON uploads
WHEN OLD.blob_hash IS NULL AND NEW.blob_hash IS NOT NULL
BEGIN
    UPDATE blobs SET refs = refs + 1, unreferenced_since = NULL WHERE hash = NEW.blob_hash;
END;

CREATE TRIGGER uploads_keep_content BEFORE UPDATE OF blob_hash ON uploads
WHEN OLD.blob_hash IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'the content of a finished upload cannot be exchanged');
END;

CREATE TRIGGER uploads_unref AFTER DELETE ON uploads
WHEN OLD.blob_hash IS NOT NULL
BEGIN
    UPDATE blobs
    SET refs = refs - 1,
        unreferenced_since = CASE WHEN refs = 1 THEN CAST(strftime('%s', 'now') AS INTEGER) ELSE NULL END
    WHERE hash = OLD.blob_hash;
END;
