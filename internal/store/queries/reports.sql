-- name: CreateReport :one
INSERT INTO reports (kind, entry_id, comment_id, category_id, label, author_name, reporter_id, reason, note, created_at)
VALUES (sqlc.arg(kind), sqlc.arg(entry_id), sqlc.narg(comment_id), sqlc.arg(category_id), sqlc.arg(label),
        sqlc.arg(author_name), sqlc.arg(reporter_id), sqlc.arg(reason), sqlc.arg(note), sqlc.arg(now))
RETURNING id;

-- name: CountOpenReportsOn :one
-- How many open reports a member has filed about one piece of content
-- (comment 0: about the entry itself).
SELECT COUNT(*) FROM reports
WHERE status = 'open' AND reporter_id = sqlc.arg(reporter_id) AND kind = sqlc.arg(kind)
  AND entry_id = sqlc.arg(entry_id) AND COALESCE(comment_id, 0) = sqlc.arg(comment_id);

-- name: CountOpenReportsBy :one
-- Open reports of a member about content that still exists.
SELECT COUNT(*) FROM reports
WHERE status = 'open' AND reporter_id = sqlc.arg(reporter_id) AND entry_id IS NOT NULL
  AND (kind = 'entry' OR comment_id IS NOT NULL);

-- name: ListOpenReportIDs :many
SELECT id FROM reports
WHERE status = 'open' AND kind = sqlc.arg(kind)
  AND entry_id = sqlc.arg(entry_id) AND COALESCE(comment_id, 0) = sqlc.arg(comment_id)
ORDER BY id;

-- name: ResolveReport :exec
UPDATE reports
SET status = 'resolved', resolution = sqlc.arg(resolution), resolved_by = sqlc.arg(resolved_by), resolved_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND status = 'open';
