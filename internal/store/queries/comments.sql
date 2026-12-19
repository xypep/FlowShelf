-- name: CreateComment :one
INSERT INTO comments (entry_id, author_id, body, created_at)
VALUES (sqlc.arg(entry_id), sqlc.arg(author_id), sqlc.arg(body), sqlc.arg(now))
RETURNING id;

-- name: GetComment :one
SELECT c.*, u.username AS author_name
FROM comments c
JOIN users u ON u.id = c.author_id
WHERE c.id = sqlc.arg(id) AND c.entry_id = sqlc.arg(entry_id);

-- name: ListLatestComments :many
-- The newest comments of an entry, newest first; callers turn them round.
SELECT c.*, u.username AS author_name
FROM comments c
JOIN users u ON u.id = c.author_id
WHERE c.entry_id = sqlc.arg(entry_id)
ORDER BY c.id DESC
LIMIT sqlc.arg(max_rows);

-- name: CountComments :one
SELECT COUNT(*) FROM comments WHERE entry_id = ?;

-- name: UpdateComment :exec
UPDATE comments
SET body = sqlc.arg(body), edited_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);

-- name: DeleteComment :execrows
DELETE FROM comments WHERE id = sqlc.arg(id) AND entry_id = sqlc.arg(entry_id);
