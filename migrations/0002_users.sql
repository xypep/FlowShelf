-- Roles: four built-in ones plus two placeholders that admins can rename.
-- "level" is the permission tier a role grants; the mapping from level to
-- allowed actions lives in code (internal/authz), not in the database.
CREATE TABLE roles (
    key       TEXT    PRIMARY KEY,
    name      TEXT    NOT NULL,
    level     TEXT    NOT NULL CHECK (level IN ('viewer', 'uploader', 'moderator', 'admin')),
    is_custom BOOLEAN NOT NULL DEFAULT 0,
    sort      INTEGER NOT NULL
);

INSERT INTO roles (key, name, level, is_custom, sort) VALUES
    ('admin',     'Admin',         'admin',     0, 1),
    ('moderator', 'Moderator',     'moderator', 0, 2),
    ('uploader',  'Uploader',      'uploader',  0, 3),
    ('viewer',    'Viewer',        'viewer',    0, 4),
    ('custom1',   'Custom role 1', 'viewer',    1, 5),
    ('custom2',   'Custom role 2', 'viewer',    1, 6);

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT    NOT NULL COLLATE NOCASE UNIQUE,
    email         TEXT    COLLATE NOCASE UNIQUE,
    password_hash TEXT    NOT NULL,
    status        TEXT    NOT NULL CHECK (status IN ('pending', 'active', 'disabled')),
    role          TEXT    NOT NULL REFERENCES roles (key),
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    last_login_at INTEGER
);

CREATE INDEX users_status ON users (status);
