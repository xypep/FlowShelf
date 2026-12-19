-- name: CreateVersion :one
INSERT INTO entry_versions (entry_id, label, changelog, created_at)
VALUES (sqlc.arg(entry_id), sqlc.arg(label), sqlc.arg(changelog), sqlc.arg(now))
RETURNING *;

-- name: ListEntryVersions :many
-- Newest first: the first row is the current version.
SELECT * FROM entry_versions WHERE entry_id = ? ORDER BY id DESC;

-- name: UpdateVersion :exec
UPDATE entry_versions
SET label = sqlc.arg(label), changelog = sqlc.arg(changelog)
WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: DeleteVersion :execrows
-- Its files go with it (ON DELETE CASCADE), which releases their content.
DELETE FROM entry_versions WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: DeleteOtherVersions :execrows
DELETE FROM entry_versions WHERE entry_id = sqlc.arg(entry_id) AND id <> sqlc.arg(keep_id);

-- name: TouchEntry :exec
UPDATE entries SET updated_at = sqlc.arg(now) WHERE id = sqlc.arg(id);
