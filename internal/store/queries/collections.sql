-- name: CreateCollection :one
INSERT INTO collections (owner_id, name, description, public, created_at, updated_at)
VALUES (sqlc.arg(owner_id), sqlc.arg(name), sqlc.arg(description), sqlc.arg(public), sqlc.arg(now), sqlc.arg(now))
RETURNING id;

-- name: GetCollection :one
SELECT c.*, u.username AS owner_name
FROM collections c
JOIN users u ON u.id = c.owner_id
WHERE c.id = ?;

-- name: ListCollectionsOfOwner :many
-- The one changed last comes first.
SELECT c.*, u.username AS owner_name
FROM collections c
JOIN users u ON u.id = c.owner_id
WHERE c.owner_id = ?
ORDER BY c.updated_at DESC, c.id DESC;

-- name: ListPublicCollectionsOfOwner :many
SELECT c.*, u.username AS owner_name
FROM collections c
JOIN users u ON u.id = c.owner_id
WHERE c.owner_id = ? AND c.public
ORDER BY c.updated_at DESC, c.id DESC;

-- name: CountCollectionsOfOwner :one
SELECT COUNT(*) FROM collections WHERE owner_id = ?;

-- name: UpdateCollection :exec
UPDATE collections
SET name = sqlc.arg(name), description = sqlc.arg(description), public = sqlc.arg(public), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: TouchCollection :exec
UPDATE collections SET updated_at = sqlc.arg(now) WHERE id = sqlc.arg(id);

-- name: DeleteCollection :execrows
DELETE FROM collections WHERE id = ?;

-- name: AddCollectionEntry :execrows
INSERT INTO collection_entries (collection_id, entry_id, added_at)
VALUES (sqlc.arg(collection_id), sqlc.arg(entry_id), sqlc.arg(now))
ON CONFLICT (collection_id, entry_id) DO NOTHING;

-- name: RemoveCollectionEntry :execrows
DELETE FROM collection_entries WHERE collection_id = sqlc.arg(collection_id) AND entry_id = sqlc.arg(entry_id);

-- name: CountCollectionEntries :one
SELECT COUNT(*) FROM collection_entries WHERE collection_id = ?;

-- name: ListCollectionIDsHolding :many
-- The collections of one member that hold an entry.
SELECT ce.collection_id
FROM collection_entries ce
JOIN collections c ON c.id = ce.collection_id
WHERE c.owner_id = sqlc.arg(owner_id) AND ce.entry_id = sqlc.arg(entry_id);
