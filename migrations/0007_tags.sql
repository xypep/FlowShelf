-- Free-form tags. A tag is stored once, in its normalised form (lower case,
-- trimmed); entries point at it.
CREATE TABLE tags (
    id   INTEGER PRIMARY KEY,
    name TEXT    NOT NULL UNIQUE
);

CREATE TABLE entry_tags (
    entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    tag_id   INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    position INTEGER NOT NULL DEFAULT 0, -- order in which the tags were entered
    PRIMARY KEY (entry_id, tag_id)
) WITHOUT ROWID;

CREATE INDEX entry_tags_tag ON entry_tags(tag_id, entry_id);
