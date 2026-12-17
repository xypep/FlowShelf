-- name: AddEntryText :one
-- A new text goes to the end of its version.
INSERT INTO entry_texts (entry_id, version_id, title, format, body, hash, meta, position, created_at)
VALUES (sqlc.arg(entry_id), sqlc.arg(version_id), sqlc.arg(title), sqlc.arg(format), sqlc.arg(body),
        sqlc.arg(hash), sqlc.arg(meta),
        (SELECT COALESCE(MAX(position), -1) + 1 FROM entry_texts t WHERE t.version_id = sqlc.arg(version_id)),
        sqlc.arg(now))
RETURNING id;

-- name: CopyTextToVersion :execrows
-- Carries a text of one version over to another version of the same entry.
INSERT INTO entry_texts (entry_id, version_id, title, format, body, hash, meta, position, created_at)
SELECT x.entry_id, sqlc.arg(to_version), x.title, x.format, x.body, x.hash, x.meta,
       (SELECT COALESCE(MAX(position), -1) + 1 FROM entry_texts t WHERE t.version_id = sqlc.arg(to_version)),
       sqlc.arg(now)
FROM entry_texts x
WHERE x.id = sqlc.arg(id) AND x.version_id = sqlc.arg(from_version);

-- name: ListEntryTexts :many
-- The texts of all versions of an entry, without their bodies (a page
-- shows a preview; see EntryTextPreviews).
SELECT id, entry_id, version_id, title, format, hash, meta, position, created_at, CAST(length(CAST(body AS BLOB)) AS INTEGER) AS size
FROM entry_texts WHERE entry_id = ? ORDER BY version_id, position, id;

-- name: EntryTextPreviews :many
-- The start of each text of a version, for the page.
SELECT id, substr(body, 1, sqlc.arg(chars)) AS preview
FROM entry_texts WHERE version_id = sqlc.arg(version_id) ORDER BY position, id;

-- name: GetEntryText :one
SELECT * FROM entry_texts WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: ListVersionTexts :many
SELECT * FROM entry_texts WHERE version_id = ? ORDER BY position, id;

-- name: DeleteEntryText :execrows
DELETE FROM entry_texts WHERE id = sqlc.arg(id) AND version_id = sqlc.arg(version_id);

-- name: ListEntryTextHashes :many
-- The texts an entry offers, over all of its versions.
SELECT DISTINCT hash FROM entry_texts WHERE entry_id = ?;
