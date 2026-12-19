-- Who set the verified mark of an entry (0016 added verified_at). The
-- mark outlives the account of the moderator who set it.
ALTER TABLE entries ADD COLUMN verified_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
