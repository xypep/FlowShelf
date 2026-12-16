-- Category tree. Every category stores its full slug path ("games/minecraft")
-- so a page address resolves with one indexed lookup. The path is unique,
-- which also makes a slug unique among its siblings.
CREATE TABLE categories (
    id          INTEGER PRIMARY KEY,
    parent_id   INTEGER REFERENCES categories(id) ON DELETE RESTRICT,
    slug        TEXT    NOT NULL,
    name        TEXT    NOT NULL,
    description TEXT    NOT NULL DEFAULT '',
    path        TEXT    NOT NULL UNIQUE,
    depth       INTEGER NOT NULL DEFAULT 0,
    sort        INTEGER NOT NULL DEFAULT 0,
    -- inherit: no restriction of its own; members: signed-in members only;
    -- roles: only the roles listed in category_roles (admins always).
    visibility  TEXT    NOT NULL DEFAULT 'inherit' CHECK (visibility IN ('inherit', 'members', 'roles')),
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE INDEX categories_parent ON categories(parent_id, sort, id);

CREATE TABLE category_roles (
    category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    role_key    TEXT    NOT NULL REFERENCES roles(key),
    PRIMARY KEY (category_id, role_key)
) WITHOUT ROWID;
