-- Members suggest categories, talk them over, and an admin accepts or
-- declines (5.6). A suggestion below a category goes with that category;
-- the people involved may leave without taking the record with them.
CREATE TABLE category_suggestions (
    id            INTEGER PRIMARY KEY,
    parent_id     INTEGER REFERENCES categories(id) ON DELETE CASCADE, -- NULL = top level
    name          TEXT NOT NULL CHECK (name <> ''),
    reason        TEXT NOT NULL CHECK (reason <> ''),
    author_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_name   TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'accepted', 'declined')),
    -- The category an accepted suggestion became.
    category_id   INTEGER REFERENCES categories(id) ON DELETE SET NULL,
    decided_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    decider_name  TEXT NOT NULL DEFAULT '',
    decided_at    INTEGER,
    decision_note TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    CHECK ((status = 'open') = (decided_at IS NULL))
);
CREATE INDEX category_suggestions_status ON category_suggestions (status, created_at);
CREATE INDEX category_suggestions_author ON category_suggestions (author_id) WHERE status = 'open';

CREATE TABLE category_suggestion_messages (
    id            INTEGER PRIMARY KEY,
    suggestion_id INTEGER NOT NULL REFERENCES category_suggestions(id) ON DELETE CASCADE,
    author_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_name   TEXT NOT NULL,
    body          TEXT NOT NULL CHECK (body <> ''),
    created_at    INTEGER NOT NULL
);
CREATE INDEX category_suggestion_messages_thread ON category_suggestion_messages (suggestion_id, id);
