-- name: ListCategoryEntryIDs :many
-- Every entry filed directly in a category, oldest first (for exports).
SELECT id FROM entries WHERE category_id = ? ORDER BY id;

-- name: RestoreEntryDates :exec
-- An imported entry keeps the dates of the export and its version setting.
UPDATE entries
SET created_at = sqlc.arg(created_at), updated_at = sqlc.arg(updated_at),
    published_at = sqlc.arg(published_at), keep_versions = sqlc.arg(keep_versions)
WHERE id = sqlc.arg(id);

-- name: RestoreVersionDate :exec
UPDATE entry_versions SET created_at = sqlc.arg(created_at)
WHERE entry_id = sqlc.arg(entry_id) AND label = sqlc.arg(label);

-- name: CountVersionFileDownloads :execrows
-- A ZIP of a whole version counts as a download of each of its files.
UPDATE entry_files SET downloads = downloads + 1
WHERE version_id = sqlc.arg(version_id) AND entry_id = sqlc.arg(entry_id);
