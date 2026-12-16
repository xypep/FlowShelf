-- name: CreateUpload :exec
INSERT INTO uploads (id, owner_id, kind, filename, size, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(owner_id), sqlc.arg(kind), sqlc.arg(filename), sqlc.arg(size), sqlc.arg(now), sqlc.arg(now));

-- name: GetUpload :one
SELECT * FROM uploads WHERE id = ?;

-- name: SaveUploadProgress :exec
UPDATE uploads
SET received = sqlc.arg(received), hash_state = sqlc.arg(hash_state), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND blob_hash IS NULL;

-- name: CompleteUpload :exec
UPDATE uploads
SET blob_hash = sqlc.arg(blob_hash), content_type = sqlc.arg(content_type),
    width = sqlc.arg(width), height = sqlc.arg(height),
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
INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at)
VALUES (sqlc.arg(entry_id), sqlc.arg(version_id), sqlc.arg(blob_hash), sqlc.arg(name), sqlc.arg(size), sqlc.arg(content_type),
        (SELECT COALESCE(MAX(position), -1) + 1 FROM entry_files f WHERE f.version_id = sqlc.arg(version_id)),
        sqlc.arg(now))
RETURNING *;

-- name: CopyFileToVersion :execrows
-- Carries a file of one version over to another version of the same entry.
-- It is the same content under the same name; its download count starts
-- anew. Like a new file it goes to the end of the version it joins.
INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at)
SELECT f.entry_id, sqlc.arg(to_version), f.blob_hash, f.name, f.size, f.content_type,
       (SELECT COALESCE(MAX(position), -1) + 1 FROM entry_files t WHERE t.version_id = sqlc.arg(to_version)),
       sqlc.arg(now)
FROM entry_files f
WHERE f.id = sqlc.arg(id) AND f.version_id = sqlc.arg(from_version);

-- name: ListEntryFiles :many
-- The files of all versions of an entry.
SELECT * FROM entry_files WHERE entry_id = ? ORDER BY version_id, position, id;

-- name: ListVersionFiles :many
SELECT * FROM entry_files WHERE version_id = ? ORDER BY position, id;

-- name: DeleteEntryFile :execrows
DELETE FROM entry_files WHERE id = sqlc.arg(id) AND version_id = sqlc.arg(version_id);

-- name: AddEntryImage :one
INSERT INTO entry_images (entry_id, blob_hash, size, width, height, position, created_at)
VALUES (sqlc.arg(entry_id), sqlc.arg(blob_hash), sqlc.arg(size), sqlc.arg(width), sqlc.arg(height),
        (SELECT COALESCE(MAX(position), -1) + 1 FROM entry_images i WHERE i.entry_id = sqlc.arg(entry_id)),
        sqlc.arg(now))
RETURNING *;

-- name: ListEntryImages :many
SELECT * FROM entry_images WHERE entry_id = ? ORDER BY position, id;

-- name: GetEntryImage :one
SELECT * FROM entry_images WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: DeleteEntryImage :execrows
DELETE FROM entry_images WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: MoveEntryImageFirst :exec
-- The picture with the lowest position is the cover of its entry.
UPDATE entry_images
SET position = (SELECT MIN(position) - 1 FROM entry_images i WHERE i.entry_id = sqlc.arg(entry_id))
WHERE entry_images.id = sqlc.arg(id) AND entry_images.entry_id = sqlc.arg(entry_id);

-- name: CountImagesOfBlob :one
SELECT COUNT(*) FROM entry_images WHERE blob_hash = ?;

-- name: StorageUsedByUser :one
-- What counts against a member's quota: the files and pictures of their
-- entries and their uploads, finished or not, at their full declared size.
-- Files of all versions count; the same content counts once per entry, so
-- a file carried over to the next version does not count again.
SELECT CAST(
    COALESCE((SELECT SUM(d.size) FROM (
        SELECT DISTINCT f.entry_id, f.blob_hash, f.size
        FROM entry_files f JOIN entries e ON e.id = f.entry_id
        WHERE e.owner_id = sqlc.arg(user_id)) d), 0)
  + COALESCE((SELECT SUM(i.size) FROM entry_images i JOIN entries e ON e.id = i.entry_id WHERE e.owner_id = sqlc.arg(user_id)), 0)
  + COALESCE((SELECT SUM(u.size) FROM uploads u WHERE u.owner_id = sqlc.arg(user_id)), 0)
AS INTEGER) AS used;

-- name: GetFileOfEntry :one
SELECT * FROM entry_files WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: CountFileDownload :execrows
UPDATE entry_files SET downloads = downloads + 1 WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: CountEntryDownload :exec
-- Not a change of the entry: updated_at stays.
UPDATE entries SET downloads = downloads + 1 WHERE id = ?;

-- name: CountDailyDownload :exec
INSERT INTO entry_daily_stats (entry_id, day, downloads) VALUES (sqlc.arg(entry_id), sqlc.arg(day), 1)
ON CONFLICT (entry_id, day) DO UPDATE SET downloads = downloads + 1;

-- name: DailyDownloads :many
SELECT day, downloads FROM entry_daily_stats WHERE entry_id = ? ORDER BY day;

-- name: CountEntryView :execrows
-- Not a change of the entry: updated_at stays.
UPDATE entries SET views = views + 1 WHERE id = ?;

-- name: CountDailyView :exec
INSERT INTO entry_daily_stats (entry_id, day, views) VALUES (sqlc.arg(entry_id), sqlc.arg(day), 1)
ON CONFLICT (entry_id, day) DO UPDATE SET views = views + 1;
