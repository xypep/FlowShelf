-- Comments below an entry.
--
-- body is the text as typed (a small subset of Markdown); it is rendered
-- and sanitised every time it is shown, never stored as HTML.
-- edited_at is the time of the last change by the author (NULL = never).
-- Comments go with their entry and with the account that wrote them.
CREATE TABLE comments (
    id         INTEGER PRIMARY KEY,
    entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    author_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body       TEXT NOT NULL CHECK (body <> ''),
    created_at INTEGER NOT NULL,
    edited_at  INTEGER
);

-- A page shows the comments of one entry in the order they were written.
CREATE INDEX comments_entry ON comments(entry_id, id);
CREATE INDEX comments_author ON comments(author_id);
