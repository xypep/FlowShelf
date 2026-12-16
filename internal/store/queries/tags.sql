-- name: UpsertTag :one
-- Returns the ID of the tag, creating it when it does not exist yet. The
-- no-op update makes RETURNING answer in both cases.
INSERT INTO tags (name) VALUES (?)
ON CONFLICT (name) DO UPDATE SET name = excluded.name
RETURNING id;

-- name: DeleteEntryTags :exec
DELETE FROM entry_tags WHERE entry_id = ?;

-- name: AddEntryTag :exec
INSERT INTO entry_tags (entry_id, tag_id, position) VALUES (?, ?, ?);

-- name: ListEntryTags :many
SELECT t.name
FROM entry_tags et
JOIN tags t ON t.id = et.tag_id
WHERE et.entry_id = ?
ORDER BY et.position, t.name;

-- name: DeleteUnusedTags :execrows
DELETE FROM tags WHERE NOT EXISTS (SELECT 1 FROM entry_tags et WHERE et.tag_id = tags.id);
