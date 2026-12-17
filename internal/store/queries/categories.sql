-- name: ListCategories :many
-- Parents always come before their children (depth), siblings in their
-- configured order.
SELECT * FROM categories ORDER BY depth, sort, id;

-- name: GetCategory :one
SELECT * FROM categories WHERE id = ?;

-- name: GetCategoryByPath :one
SELECT * FROM categories WHERE path = ?;

-- name: CreateCategory :one
INSERT INTO categories (parent_id, slug, name, description, path, depth, sort, visibility, upload_max_bytes, upload_types, text_contents, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: UpdateCategory :exec
UPDATE categories
SET slug = ?, name = ?, description = ?, visibility = ?, upload_max_bytes = ?, upload_types = ?, text_contents = ?, updated_at = ?
WHERE id = ?;

-- name: SetCategoryParent :exec
UPDATE categories SET parent_id = ?, sort = ?, updated_at = ? WHERE id = ?;

-- name: SetCategorySort :exec
UPDATE categories SET sort = ? WHERE id = ?;

-- name: RebaseCategoryPaths :exec
-- Rewrites the path of a category and its whole subtree after a move or a
-- slug change. Slugs contain only [a-z0-9-], so LIKE needs no escaping.
UPDATE categories
SET path = CAST(sqlc.arg(new_path) AS TEXT) || substr(path, length(CAST(sqlc.arg(old_path) AS TEXT)) + 1),
    depth = depth + sqlc.arg(depth_delta)
WHERE path = CAST(sqlc.arg(old_path) AS TEXT) OR path LIKE CAST(sqlc.arg(old_path) AS TEXT) || '/%';

-- name: CountChildCategories :one
SELECT COUNT(*) FROM categories WHERE parent_id = ?;

-- name: MaxRootCategorySort :one
SELECT CAST(COALESCE(MAX(sort), 0) AS INTEGER) FROM categories WHERE parent_id IS NULL;

-- name: MaxChildCategorySort :one
SELECT CAST(COALESCE(MAX(sort), 0) AS INTEGER) FROM categories WHERE parent_id = ?;

-- name: DeleteCategory :execrows
DELETE FROM categories WHERE id = ?;

-- name: ListCategoryRoles :many
SELECT category_id, role_key FROM category_roles ORDER BY category_id, role_key;

-- name: DeleteCategoryRoles :exec
DELETE FROM category_roles WHERE category_id = ?;

-- name: AddCategoryRole :exec
INSERT INTO category_roles (category_id, role_key) VALUES (?, ?);
