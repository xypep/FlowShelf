-- Repository sync: entries whose files come from a repository and are
-- kept up to date from there.

-- The services repositories are fetched from. GitHub is there from the
-- start; an admin adds others (a Forgejo, a GitLab). Members choose among
-- these: the server never contacts a host nobody with admin rights named.
CREATE TABLE sync_hosts (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('github', 'gitea', 'gitlab')),
    name       TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK (name <> ''),
    -- Address of the service for people ("https://codeberg.org"), without
    -- a trailing slash.
    base_url   TEXT NOT NULL UNIQUE CHECK (base_url <> ''),
    created_at INTEGER NOT NULL
);

INSERT INTO sync_hosts (id, kind, name, base_url, created_at)
VALUES (1, 'github', 'GitHub', 'https://github.com', CAST(strftime('%s', 'now') AS INTEGER));

-- One row per synced entry: where its files come from, how often to look,
-- and what the last look found.
CREATE TABLE entry_sync (
    entry_id   INTEGER PRIMARY KEY REFERENCES entries(id) ON DELETE CASCADE,
    host_id    INTEGER NOT NULL REFERENCES sync_hosts(id) ON DELETE RESTRICT,
    -- Path of the repository on the host ("owner/name").
    repo       TEXT NOT NULL CHECK (repo <> ''),
    -- 'releases': the files of the latest release. 'files': a file, or the
    -- files directly in a folder, on a branch.
    mode       TEXT NOT NULL CHECK (mode IN ('releases', 'files')),
    path       TEXT NOT NULL DEFAULT '',
    -- Branch or tag; '' is the default branch.
    ref        TEXT NOT NULL DEFAULT '',
    -- Seconds between two checks.
    interval_s INTEGER NOT NULL CHECK (interval_s >= 3600),
    -- Access token for a private repository, encrypted with a key derived
    -- from the instance's secret key. NULL: none.
    token      BLOB,

    -- 'pending': not checked yet. 'ok': the entry has what the repository
    -- has. 'found': something new was seen and is being fetched.
    -- 'failed': the last check did not work; message says why.
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ok', 'found', 'failed')),
    message    TEXT NOT NULL DEFAULT '',
    -- What the last successful check saw: the host's ETag, the release or
    -- commit, and for files the content of each one (JSON: name -> hash).
    etag       TEXT NOT NULL DEFAULT '',
    seen       TEXT NOT NULL DEFAULT '',
    seen_files TEXT NOT NULL DEFAULT '',
    -- Failed checks in a row; decides how long to wait before the next.
    failures   INTEGER NOT NULL DEFAULT 0,
    checked_at INTEGER,
    -- When a check last brought a new version.
    changed_at INTEGER,
    -- When the next check is due. Kept in the database so that checks
    -- missed while the server was off are caught up after the start.
    next_at    INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX entry_sync_due ON entry_sync(next_at);
CREATE INDEX entry_sync_host ON entry_sync(host_id);
