-- Moderation: members report entries and comments, moderators work the
-- reports off. An entry a moderator has hidden is only seen by its owner
-- and by moderators until it is restored.
ALTER TABLE entries ADD COLUMN hidden_at INTEGER;

CREATE TABLE reports (
    id          INTEGER PRIMARY KEY,
    -- What was reported. A report on a comment also names the entry the
    -- comment stands under. Both turn NULL when the content is deleted;
    -- the report stays as a record of what was decided.
    kind        TEXT NOT NULL CHECK (kind IN ('entry', 'comment')),
    entry_id    INTEGER REFERENCES entries(id) ON DELETE SET NULL,
    comment_id  INTEGER REFERENCES comments(id) ON DELETE SET NULL,
    -- Where the entry was filed then: it decides which moderators may
    -- read the record once the entry itself is gone.
    category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
    -- What the content was called when it was reported (title of the
    -- entry, start of the comment) and who had written it.
    label       TEXT NOT NULL,
    author_name TEXT NOT NULL DEFAULT '',
    reporter_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    reason      TEXT NOT NULL CHECK (reason IN ('spam', 'offensive', 'harmful', 'copyright', 'broken', 'other')),
    note        TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    -- How it was resolved: the content was hidden or deleted, or the
    -- report was dismissed.
    resolution  TEXT CHECK (resolution IN ('hidden', 'deleted', 'dismissed')),
    resolved_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    resolved_at INTEGER,
    created_at  INTEGER NOT NULL,
    CHECK ((status = 'open') = (resolution IS NULL))
);

-- The queue reads what is open, oldest first.
CREATE INDEX reports_open ON reports(created_at) WHERE status = 'open';
-- The record reads what was decided, latest first.
CREATE INDEX reports_resolved ON reports(resolved_at) WHERE status = 'resolved';
-- One open report per member and content.
CREATE UNIQUE INDEX reports_once ON reports(reporter_id, kind, entry_id, COALESCE(comment_id, 0)) WHERE status = 'open';
