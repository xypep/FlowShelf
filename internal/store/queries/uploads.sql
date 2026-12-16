-- name: CreateUpload :exec
INSERT INTO uploads (id, owner_id, filename, size, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(owner_id), sqlc.arg(filename), sqlc.arg(size), sqlc.arg(now), sqlc.arg(now));

-- name: GetUpload :one
SELECT * FROM uploads WHERE id = ?;

-- name: SaveUploadProgress :exec
UPDATE uploads
SET received = sqlc.arg(received), hash_state = sqlc.arg(hash_state), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND blob_hash IS NULL;

-- name: CompleteUpload :exec
UPDATE uploads
SET blob_hash = sqlc.arg(blob_hash), content_type = sqlc.arg(content_type),
    hash_state = NULL, updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND blob_hash IS NULL AND received = size;

-- name: DeleteUpload :execrows
DELETE FROM uploads WHERE id = ?;

-- name: CountOpenUploads :one
-- Uploads of a member that are not attached to an entry yet.
SELECT COUNT(*) FROM uploads WHERE owner_id = ?;

-- name: ListIdleUploads :many
SELECT id FROM uploads WHERE updated_at <= sqlc.arg(cutoff) ORDER BY updated_at LIMIT sqlc.arg(max_rows);

-- name: AddEntryFile :one
INSERT INTO entry_files (entry_id, blob_hash, name, size, content_type, position, created_at)
VALUES (sqlc.arg(entry_id), sqlc.arg(blob_hash), sqlc.arg(name), sqlc.arg(size), sqlc.arg(content_type),
        (SELECT COALESCE(MAX(position), -1) + 1 FROM entry_files f WHERE f.entry_id = sqlc.arg(entry_id)),
        sqlc.arg(now))
RETURNING *;

-- name: ListEntryFiles :many
SELECT * FROM entry_files WHERE entry_id = ? ORDER BY position, id;

-- name: GetEntryFile :one
SELECT * FROM entry_files WHERE id = ?;

-- name: DeleteEntryFile :execrows
DELETE FROM entry_files WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: CountEntryFiles :one
SELECT COUNT(*) FROM entry_files WHERE entry_id = ?;

-- name: EntryFileNames :many
SELECT name FROM entry_files WHERE entry_id = ?;

-- name: StorageUsedByUser :one
-- What counts against a member's quota: the files of their entries and
-- their uploads, finished or not, at their full declared size.
SELECT CAST(
    COALESCE((SELECT SUM(f.size) FROM entry_files f JOIN entries e ON e.id = f.entry_id WHERE e.owner_id = sqlc.arg(user_id)), 0)
  + COALESCE((SELECT SUM(u.size) FROM uploads u WHERE u.owner_id = sqlc.arg(user_id)), 0)
AS INTEGER) AS used;
