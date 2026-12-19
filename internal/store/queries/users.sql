-- name: CreateUser :one
INSERT INTO users (username, email, password_hash, status, role, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = ?;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = ?;

-- name: ListUsers :many
SELECT * FROM users ORDER BY username;

-- name: ListUsersByStatus :many
SELECT * FROM users WHERE status = ? ORDER BY created_at;

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: CountActiveAdmins :one
SELECT count(*) FROM users
WHERE status = 'active' AND role IN (SELECT key FROM roles WHERE level = 'admin');

-- name: CountAdmins :one
SELECT count(*) FROM users WHERE role IN (SELECT key FROM roles WHERE level = 'admin');

-- name: UpdateUserStatus :exec
UPDATE users SET status = ?, updated_at = ? WHERE id = ?;

-- name: UpdateUserRole :exec
UPDATE users SET role = ?, updated_at = ? WHERE id = ?;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?;

-- name: UpdateUserEmail :exec
UPDATE users SET email = ?, updated_at = ? WHERE id = ?;

-- name: TouchUserLogin :exec
UPDATE users SET last_login_at = ? WHERE id = ?;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = ?;

-- name: ListRoles :many
SELECT * FROM roles ORDER BY sort;

-- name: GetRole :one
SELECT * FROM roles WHERE key = ?;

-- name: UpdateCustomRole :execrows
UPDATE roles SET name = ?, level = ? WHERE key = ? AND is_custom = 1;

-- name: SetRoleQuota :execrows
UPDATE roles SET quota_bytes = ? WHERE key = ?;

-- name: UserQuota :one
-- The storage quota of the member's role; NULL = unlimited.
SELECT r.quota_bytes FROM users u JOIN roles r ON r.key = u.role WHERE u.id = ?;
