-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at)
VALUES (?, ?, ?, ?, ?);

-- name: GetSessionIdentity :one
SELECT sqlc.embed(s), sqlc.embed(u), sqlc.embed(r)
FROM sessions s
JOIN users u ON u.id = s.user_id
JOIN roles r ON r.key = u.role
WHERE s.token_hash = ?;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE id = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = ?;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = ?;

-- name: DeleteOtherUserSessions :exec
DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= ?;

-- name: CountUserSessions :one
SELECT count(*) FROM sessions WHERE user_id = ?;
