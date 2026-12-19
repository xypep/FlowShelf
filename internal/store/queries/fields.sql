-- name: ListFieldsOfCategories :many
SELECT * FROM category_fields
WHERE category_id IN (sqlc.slice('category_ids'))
ORDER BY category_id, sort, id;

-- name: GetField :one
SELECT * FROM category_fields WHERE id = ?;

-- name: CreateField :one
INSERT INTO category_fields (category_id, label, type, required, unit, sort, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: UpdateField :exec
UPDATE category_fields SET label = ?, required = ?, unit = ?, updated_at = ? WHERE id = ?;

-- name: SetFieldSort :exec
UPDATE category_fields SET sort = ? WHERE id = ?;

-- name: MaxFieldSort :one
SELECT CAST(COALESCE(MAX(sort), 0) AS INTEGER) FROM category_fields WHERE category_id = ?;

-- name: DeleteField :execrows
DELETE FROM category_fields WHERE id = ?;

-- name: ListFieldOptions :many
SELECT * FROM category_field_options
WHERE field_id IN (sqlc.slice('field_ids'))
ORDER BY field_id, sort, id;

-- name: CreateFieldOption :one
INSERT INTO category_field_options (field_id, label, sort) VALUES (?, ?, ?) RETURNING *;

-- name: RenameFieldOption :exec
UPDATE category_field_options SET label = ? WHERE id = ? AND field_id = ?;

-- name: DeleteFieldOption :exec
DELETE FROM category_field_options WHERE id = ? AND field_id = ?;

-- name: CountEntriesWithField :one
SELECT COUNT(DISTINCT entry_id) FROM entry_field_values WHERE field_id = ?;

-- name: DeleteEntryFieldValues :exec
DELETE FROM entry_field_values WHERE entry_id = ?;

-- name: InsertEntryFieldValue :exec
INSERT INTO entry_field_values (entry_id, field_id, position, option_id, text_value, num_value, num_value2, num_value3)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListEntryFieldValues :many
SELECT * FROM entry_field_values WHERE entry_id = ? ORDER BY field_id, position;

-- name: MaxFieldOptionSort :one
SELECT CAST(COALESCE(MAX(sort), 0) AS INTEGER) FROM category_field_options WHERE field_id = ?;
