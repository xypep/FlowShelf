-- name: CreateEntry :one
INSERT INTO entries (category_id, owner_id, title, description, visibility, status,
                     original_author, source_url, license, anonymous_download,
                     created_at, updated_at, published_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, sqlc.arg(now), sqlc.arg(now), sqlc.narg(published_at))
RETURNING *;

-- name: GetEntry :one
SELECT * FROM entries WHERE id = ?;
