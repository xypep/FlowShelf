-- Stored file contents, addressed by their SHA-256. The bytes live on disk
-- under DATA_DIR/blobs; a row says the content exists and how many things
-- point to it. Identical content is stored once.
CREATE TABLE blobs (
    hash               TEXT PRIMARY KEY CHECK (length(hash) = 64),
    size               INTEGER NOT NULL CHECK (size >= 0),
    -- Number of references (files of entries, later: versions, pictures).
    refs               INTEGER NOT NULL DEFAULT 0 CHECK (refs >= 0),
    created_at         INTEGER NOT NULL,
    -- Since when nothing points to the content; NULL while refs > 0.
    -- Unreferenced content is removed after a grace period.
    unreferenced_since INTEGER,
    CHECK ((refs = 0) = (unreferenced_since IS NOT NULL))
) WITHOUT ROWID;

CREATE INDEX blobs_unreferenced ON blobs(unreferenced_since) WHERE refs = 0;
