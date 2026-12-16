-- Preview pictures of entries.
--
-- A picture is uploaded like a file, but as kind 'image': when the upload
-- completes the server checks that it really is a picture and notes its
-- size in pixels (as shown, after turning it upright).
ALTER TABLE uploads ADD COLUMN kind TEXT NOT NULL DEFAULT 'file' CHECK (kind IN ('file', 'image'));
ALTER TABLE uploads ADD COLUMN width INTEGER;
ALTER TABLE uploads ADD COLUMN height INTEGER;

-- The original stays in the file store (it is never served); pages show
-- the previews internal/images makes from it. The picture with the lowest
-- position is the cover of the entry.
CREATE TABLE entry_images (
    id         INTEGER PRIMARY KEY,
    entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    blob_hash  TEXT NOT NULL REFERENCES blobs(hash) ON DELETE RESTRICT,
    size       INTEGER NOT NULL CHECK (size >= 0),
    width      INTEGER NOT NULL CHECK (width > 0),
    height     INTEGER NOT NULL CHECK (height > 0),
    position   INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE INDEX entry_images_entry ON entry_images(entry_id, position, id);
CREATE INDEX entry_images_blob ON entry_images(blob_hash);

-- Reference counts of the contents, like for entry_files (migration 0011).
CREATE TRIGGER entry_images_ref AFTER INSERT ON entry_images
BEGIN
    UPDATE blobs SET refs = refs + 1, unreferenced_since = NULL WHERE hash = NEW.blob_hash;
END;

CREATE TRIGGER entry_images_unref AFTER DELETE ON entry_images
BEGIN
    UPDATE blobs
    SET refs = refs - 1,
        unreferenced_since = CASE WHEN refs = 1 THEN CAST(strftime('%s', 'now') AS INTEGER) ELSE NULL END
    WHERE hash = OLD.blob_hash;
END;

CREATE TRIGGER entry_images_keep_content BEFORE UPDATE OF blob_hash ON entry_images
BEGIN
    SELECT RAISE(ABORT, 'the content of a picture cannot be exchanged');
END;
