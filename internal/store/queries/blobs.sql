-- name: GetBlob :one
SELECT * FROM blobs WHERE hash = ?;

-- name: BlobExists :one
SELECT EXISTS (SELECT 1 FROM blobs WHERE hash = ?);

-- name: PutBlob :exec
-- Records stored content. Content that is already known but unreferenced
-- gets a fresh grace period: someone just delivered it again and is about
-- to point to it.
INSERT INTO blobs (hash, size, refs, created_at, unreferenced_since)
VALUES (sqlc.arg(hash), sqlc.arg(size), 0, sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (hash) DO UPDATE
SET unreferenced_since = CASE WHEN blobs.refs = 0 THEN excluded.unreferenced_since ELSE NULL END;

-- name: RefBlob :execrows
UPDATE blobs SET refs = refs + 1, unreferenced_since = NULL WHERE hash = ?;

-- name: UnrefBlob :execrows
UPDATE blobs
SET refs = refs - 1,
    unreferenced_since = CASE WHEN refs = 1 THEN sqlc.arg(now) ELSE NULL END
WHERE hash = sqlc.arg(hash) AND refs > 0;

-- name: ListExpiredBlobs :many
SELECT hash, size FROM blobs
WHERE refs = 0 AND unreferenced_since <= sqlc.arg(cutoff)
ORDER BY unreferenced_since
LIMIT sqlc.arg(max_rows);

-- name: DeleteExpiredBlob :execrows
-- Checks the condition again: the content may have been referenced or
-- delivered anew since it was listed.
DELETE FROM blobs WHERE hash = sqlc.arg(hash) AND refs = 0 AND unreferenced_since <= sqlc.arg(cutoff);

-- name: BlobTotals :one
SELECT COUNT(*) AS blobs, CAST(COALESCE(SUM(size), 0) AS INTEGER) AS bytes FROM blobs;
