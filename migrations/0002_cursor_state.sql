-- Parser state saved with a cursor. It only caches what can be rebuilt by
-- reading the source again, so it may be emptied at any time.
-- IF NOT EXISTS: databases written before this migration already have it.
CREATE TABLE IF NOT EXISTS cursor_state (
    source_id   TEXT PRIMARY KEY,
    byte_offset INTEGER NOT NULL,
    fingerprint TEXT NOT NULL,
    state       TEXT NOT NULL
) STRICT;
