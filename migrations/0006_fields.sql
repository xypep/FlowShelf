-- Entries are what the archive is about. The table is created here, ahead of
-- the entry pages, because field values and their filter queries need a row
-- to hang on. A category that still holds entries cannot be deleted.
CREATE TABLE entries (
    id                 INTEGER PRIMARY KEY,
    category_id        INTEGER NOT NULL REFERENCES categories(id) ON DELETE RESTRICT,
    owner_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    title              TEXT    NOT NULL,
    description        TEXT    NOT NULL DEFAULT '',
    -- Uploads start private: nothing becomes visible by accident.
    visibility         TEXT    NOT NULL DEFAULT 'private' CHECK (visibility IN ('public', 'unlisted', 'private')),
    status             TEXT    NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
    original_author    TEXT    NOT NULL DEFAULT '',
    source_url         TEXT    NOT NULL DEFAULT '',
    license            TEXT    NOT NULL DEFAULT '',
    anonymous_download BOOLEAN NOT NULL DEFAULT FALSE,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    published_at       INTEGER
);

CREATE INDEX entries_category ON entries(category_id, id);
CREATE INDEX entries_owner ON entries(owner_id, id);

-- Fields an admin defines for a category. They also apply to every
-- subcategory. The type of a field never changes after creation.
CREATE TABLE category_fields (
    id          INTEGER PRIMARY KEY,
    category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    label       TEXT    NOT NULL COLLATE NOCASE,
    type        TEXT    NOT NULL CHECK (type IN ('text', 'number', 'select', 'multiselect', 'bool', 'dimensions')),
    required    BOOLEAN NOT NULL DEFAULT FALSE,
    unit        TEXT    NOT NULL DEFAULT '',
    sort        INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE (category_id, label)
);

-- Choices of select and multiselect fields. Values point at the option row,
-- so renaming an option keeps every stored value.
CREATE TABLE category_field_options (
    id       INTEGER PRIMARY KEY,
    field_id INTEGER NOT NULL REFERENCES category_fields(id) ON DELETE CASCADE,
    label    TEXT    NOT NULL COLLATE NOCASE,
    sort     INTEGER NOT NULL DEFAULT 0,
    UNIQUE (field_id, label)
);

-- One row per stored value; a multiselect has one row per chosen option.
--   text:        text_value
--   number:      num_value
--   bool:        num_value (1 = yes, 0 = no)
--   dimensions:  num_value × num_value2 × num_value3 (width, height, depth)
--   select(s):   option_id
CREATE TABLE entry_field_values (
    entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    field_id   INTEGER NOT NULL REFERENCES category_fields(id) ON DELETE CASCADE,
    position   INTEGER NOT NULL DEFAULT 0,
    option_id  INTEGER REFERENCES category_field_options(id) ON DELETE CASCADE,
    text_value TEXT,
    num_value  REAL,
    num_value2 REAL,
    num_value3 REAL,
    PRIMARY KEY (entry_id, field_id, position)
) WITHOUT ROWID;

CREATE INDEX entry_field_values_option ON entry_field_values(field_id, option_id);
CREATE INDEX entry_field_values_num ON entry_field_values(field_id, num_value);
