-- name: CreateEntry :one
INSERT INTO entries (category_id, owner_id, title, description, visibility, status,
                     original_author, source_url, license, anonymous_download, keep_versions,
                     created_at, updated_at, published_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, sqlc.arg(now), sqlc.arg(now), sqlc.narg(published_at))
RETURNING *;

-- name: GetEntry :one
SELECT * FROM entries WHERE id = ?;

-- name: UpdateEntry :exec
UPDATE entries
SET category_id        = sqlc.arg(category_id),
    title              = sqlc.arg(title),
    description        = sqlc.arg(description),
    visibility         = sqlc.arg(visibility),
    status             = sqlc.arg(status),
    original_author    = sqlc.arg(original_author),
    source_url         = sqlc.arg(source_url),
    license            = sqlc.arg(license),
    anonymous_download = sqlc.arg(anonymous_download),
    keep_versions      = sqlc.arg(keep_versions),
    updated_at         = sqlc.arg(now),
    published_at       = sqlc.narg(published_at)
WHERE id = sqlc.arg(id);

-- name: DeleteEntry :execrows
DELETE FROM entries WHERE id = ?;

-- name: ListEntryVideos :many
SELECT video_id FROM entry_videos WHERE entry_id = ? ORDER BY position;

-- name: DeleteEntryVideos :exec
DELETE FROM entry_videos WHERE entry_id = ?;

-- name: AddEntryVideo :exec
INSERT INTO entry_videos (entry_id, position, video_id) VALUES (?, ?, ?);

-- name: ListVideoIDs :many
SELECT DISTINCT video_id FROM entry_videos ORDER BY video_id;

-- name: SetEntryHidden :exec
-- Takes the entry out of sight, or restores it (NULL).
UPDATE entries SET hidden_at = sqlc.narg(hidden_at) WHERE id = sqlc.arg(id);

-- name: ClearEntryMarks :exec
-- An entry that goes out of sight loses its pin and its verified mark.
UPDATE entries SET pinned_at = NULL, verified_at = NULL, verified_by = NULL WHERE id = ?;

-- name: SetEntryPinned :exec
-- Pins the entry on the home page, or takes the pin away (NULL).
UPDATE entries SET pinned_at = sqlc.narg(pinned_at) WHERE id = sqlc.arg(id);

-- name: SetEntryVerified :exec
-- Sets the verified mark, or removes it (both arguments NULL).
UPDATE entries
SET verified_at = sqlc.narg(verified_at),
    verified_by = sqlc.narg(verified_by)
WHERE id = sqlc.arg(id);

-- name: ListEntryContentHashes :many
-- The contents an entry offers for download, over all of its versions.
SELECT DISTINCT blob_hash FROM entry_files WHERE entry_id = ?;
