-- Download counters. One download is counted where it starts (a request
-- for the beginning of a file); continuing an interrupted download does
-- not count again.
--
-- The totals live next to what they count, so pages show them without a
-- sum. The per-day rows are for the statistics page (days are UTC,
-- YYYY-MM-DD).
ALTER TABLE entries ADD COLUMN downloads INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0);
ALTER TABLE entry_files ADD COLUMN downloads INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0);

CREATE TABLE entry_daily_stats (
    entry_id  INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    day       TEXT NOT NULL CHECK (day GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    downloads INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0),
    PRIMARY KEY (entry_id, day)
) WITHOUT ROWID;
