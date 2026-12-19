-- YouTube videos linked from an entry. Only the video ID is stored; the
-- page shows a link with a locally cached thumbnail, never a player.
CREATE TABLE entry_videos (
    entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    video_id TEXT    NOT NULL,
    PRIMARY KEY (entry_id, position),
    UNIQUE (entry_id, video_id)
) WITHOUT ROWID;

CREATE INDEX entries_updated ON entries(updated_at, id);
