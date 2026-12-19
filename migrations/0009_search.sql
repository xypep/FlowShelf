-- Full-text index over entries. One row per entry, rowid = entries.id.
-- The application writes the rows (the description is indexed as plain
-- text, tags and author names come from other tables); the trigger only
-- makes sure a deleted entry never stays findable.
CREATE VIRTUAL TABLE entry_search USING fts5(
    title,
    description,
    tags,
    author,
    tokenize = 'unicode61 remove_diacritics 2',
    prefix = '2 3'
);

CREATE TRIGGER entries_search_delete AFTER DELETE ON entries
BEGIN
    DELETE FROM entry_search WHERE rowid = OLD.id;
END;
