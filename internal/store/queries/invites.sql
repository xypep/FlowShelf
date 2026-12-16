-- name: CreateInvite :one
INSERT INTO invites (token_hash, role, note, created_by, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetInviteByHash :one
SELECT * FROM invites WHERE token_hash = ?;

-- name: GetInvite :one
SELECT * FROM invites WHERE id = ?;

-- name: ListInvites :many
SELECT * FROM invites ORDER BY created_at DESC, id DESC;

-- name: ClaimInvite :execrows
-- Marks the invite as used, but only if it is still open. The row count tells
-- the caller whether it won the race.
UPDATE invites SET used_at = sqlc.arg(now), used_by = sqlc.arg(user_id)
WHERE id = sqlc.arg(id) AND used_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(now);

-- name: RevokeInvite :execrows
UPDATE invites SET revoked_at = ? WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL;

-- name: DeleteStaleInvites :execrows
DELETE FROM invites WHERE (expires_at <= sqlc.arg(cutoff) OR used_at <= sqlc.arg(cutoff) OR revoked_at <= sqlc.arg(cutoff));
