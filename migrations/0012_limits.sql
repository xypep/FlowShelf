-- Upload rules below the instance-wide limit of the config file.
--
-- A category can set its own size limit per file and its own list of
-- allowed file types; without a value it uses what its parent uses, and a
-- top-level category the instance values. upload_types holds file endings
-- as "zip, png" (see internal/limits); '' means "no list of its own".
ALTER TABLE categories ADD COLUMN upload_max_bytes INTEGER CHECK (upload_max_bytes IS NULL OR upload_max_bytes > 0);
ALTER TABLE categories ADD COLUMN upload_types TEXT NOT NULL DEFAULT '';

-- How much one member with this role may store in total (files of their
-- entries plus uploads on the way). NULL = unlimited.
ALTER TABLE roles ADD COLUMN quota_bytes INTEGER CHECK (quota_bytes IS NULL OR quota_bytes > 0);
