-- Text contents: an entry can offer texts next to its files (a Factorio
-- blueprint string, a config snippet). They live in the database, not in
-- the file store, and belong to a version like files do.

CREATE TABLE entry_texts (
    id         INTEGER PRIMARY KEY,
    entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    version_id INTEGER NOT NULL REFERENCES entry_versions(id) ON DELETE CASCADE,
    -- Optional name shown above the text ("Main bus, early game").
    title      TEXT NOT NULL DEFAULT '',
    format     TEXT NOT NULL CHECK (format IN ('plain', 'factorio-blueprint')),
    body       TEXT NOT NULL CHECK (body <> ''),
    -- SHA-256 of the body (hex): tells a new text from one already there.
    hash       TEXT NOT NULL,
    -- What the format reads from the body (JSON; for blueprints label,
    -- kind, counts and game version). '{}' for plain text.
    meta       TEXT NOT NULL DEFAULT '{}',
    position   INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE INDEX entry_texts_version ON entry_texts(version_id, position, id);
CREATE INDEX entry_texts_entry ON entry_texts(entry_id);

-- Whether entries of a category may have text contents: 'on', 'off', or
-- 'inherit' from the category above (at the top level: off).
ALTER TABLE categories ADD COLUMN text_contents TEXT NOT NULL DEFAULT 'inherit'
    CHECK (text_contents IN ('inherit', 'on', 'off'));
