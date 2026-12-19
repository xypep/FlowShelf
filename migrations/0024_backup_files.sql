-- Stored content an automatic backup refers to. A backup holds a copy of
-- the database, not the files: those stay in the content store, so the
-- store's cleanup must leave every file a kept backup needs. The backup
-- service rebuilds this list from the backups on disk whenever they change.

CREATE TABLE backup_files (
    hash TEXT PRIMARY KEY
) WITHOUT ROWID;
