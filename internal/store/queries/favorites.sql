-- name: AddFavorite :exec
INSERT INTO favorites (user_id, entry_id, created_at)
VALUES (sqlc.arg(user_id), sqlc.arg(entry_id), sqlc.arg(now))
ON CONFLICT (user_id, entry_id) DO NOTHING;

-- name: RemoveFavorite :exec
DELETE FROM favorites WHERE user_id = sqlc.arg(user_id) AND entry_id = sqlc.arg(entry_id);

-- name: IsFavorite :one
SELECT EXISTS (SELECT 1 FROM favorites WHERE user_id = sqlc.arg(user_id) AND entry_id = sqlc.arg(entry_id));

-- name: CountFavorites :one
SELECT COUNT(*) FROM favorites WHERE entry_id = ?;
