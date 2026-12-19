-- name: ClearBackupFiles :exec
DELETE FROM backup_files;

-- name: AddBackupFile :exec
INSERT OR IGNORE INTO backup_files (hash) VALUES (?);
