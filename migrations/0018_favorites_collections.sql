-- Favourites: the entries a member marked for themselves. The list is
-- private; only how many members marked an entry is shown with it.
CREATE TABLE favorites (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, entry_id)
) WITHOUT ROWID;

-- "How many marked this entry" reads by entry.
CREATE INDEX favorites_entry ON favorites(entry_id);

-- Collections: named lists of entries, one's own or other people's. A
-- collection is private (only its owner sees it) or public (it shows up
-- on the owner's profile).
CREATE TABLE collections (
    id          INTEGER PRIMARY KEY,
    owner_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- Unique per owner, compared without regard to case.
    name        TEXT NOT NULL COLLATE NOCASE CHECK (name <> ''),
    description TEXT NOT NULL DEFAULT '',
    public      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE (owner_id, name)
);

CREATE TABLE collection_entries (
    collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    entry_id      INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    added_at      INTEGER NOT NULL,
    PRIMARY KEY (collection_id, entry_id)
) WITHOUT ROWID;

-- "Which of my collections hold this entry" reads by entry.
CREATE INDEX collection_entries_entry ON collection_entries(entry_id);
