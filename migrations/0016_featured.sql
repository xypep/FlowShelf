-- What the home page ranks and shows.
--
-- views:       how often the page of an entry was opened. Counted like
--              downloads: the total next to the entry, one row per day for
--              "trending" and the statistics page.
-- verified_at: when a moderator confirmed the entry (NULL = not verified).
-- pinned_at:   when an admin pinned the entry to the top of the home page
--              (NULL = not pinned; the latest pin comes first).
ALTER TABLE entries ADD COLUMN views INTEGER NOT NULL DEFAULT 0 CHECK (views >= 0);
ALTER TABLE entries ADD COLUMN verified_at INTEGER;
ALTER TABLE entries ADD COLUMN pinned_at INTEGER;
ALTER TABLE entry_daily_stats ADD COLUMN views INTEGER NOT NULL DEFAULT 0 CHECK (views >= 0);

CREATE INDEX entries_pinned ON entries(pinned_at) WHERE pinned_at IS NOT NULL;
-- "The last seven days" reads the statistics by day, not by entry.
CREATE INDEX entry_daily_stats_day ON entry_daily_stats(day, entry_id);
