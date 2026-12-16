-- Invite links. Like session tokens, only a hash of the link token is stored.
-- An invite is single-use: used_at is set atomically when an account is created.
CREATE TABLE invites (
    id         INTEGER PRIMARY KEY,
    token_hash TEXT    NOT NULL UNIQUE,
    role       TEXT    NOT NULL REFERENCES roles (key),
    note       TEXT    NOT NULL DEFAULT '',
    created_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER,
    used_by    INTEGER REFERENCES users (id) ON DELETE SET NULL,
    revoked_at INTEGER
);

CREATE INDEX invites_created ON invites (created_at);
