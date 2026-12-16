-- Instance settings that admins change at runtime (key/value).
-- Deployment settings (access mode, data dir, …) live in the config file instead.
CREATE TABLE settings (
    key        TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
);
