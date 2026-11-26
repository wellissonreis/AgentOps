CREATE TABLE projects (
    id             INTEGER PRIMARY KEY,
    slug           TEXT NOT NULL UNIQUE,
    content_policy TEXT NOT NULL CHECK (content_policy IN ('metadata','content'))
) STRICT;

CREATE TABLE sessions (
    id                TEXT PRIMARY KEY,
    project_id        INTEGER NOT NULL REFERENCES projects(id),
    source_session_id TEXT NOT NULL,
    provider          TEXT NOT NULL,
    account           TEXT NOT NULL,
    model             TEXT,
    agent             TEXT,
    reasoning_effort  TEXT,
    started_at        TEXT,
    ended_at          TEXT,
    provenance        TEXT NOT NULL,
    UNIQUE (project_id, provider, account, source_session_id)
) STRICT;

-- Written only after sanitization (AO-02). AO-01 has no writer.
CREATE TABLE contents (
    id              TEXT PRIMARY KEY,
    text            TEXT NOT NULL,
    original_size   INTEGER NOT NULL,
    sanitized_size  INTEGER NOT NULL,
    sha256          TEXT NOT NULL,
    truncated       INTEGER,
    redaction_flags TEXT,
    policy          TEXT NOT NULL
) STRICT;

CREATE TABLE events (
    event_id         TEXT PRIMARY KEY,
    source           TEXT NOT NULL,
    source_version   TEXT,
    native_id        TEXT NOT NULL,
    native_offset    INTEGER,
    project_id       INTEGER NOT NULL REFERENCES projects(id),
    provider         TEXT NOT NULL,
    account          TEXT NOT NULL,
    session_id       TEXT REFERENCES sessions(id),
    task_id          TEXT,
    attempt_id       TEXT,
    correlation_id   TEXT,
    parent_id        TEXT,
    agent            TEXT,
    model            TEXT,
    kind             TEXT NOT NULL,
    ts               TEXT,
    ingested_at      TEXT NOT NULL,
    status           TEXT,
    payload_metadata TEXT,
    content_id       TEXT REFERENCES contents(id),
    quality          TEXT NOT NULL CHECK (quality IN ('observed','derived','estimated','unknown'))
) STRICT;

CREATE INDEX events_project_ts ON events (project_id, ts);
CREATE INDEX events_session_ts ON events (session_id, ts);

-- NULL means unavailable; zero means observed (or correctly derived) zero.
CREATE TABLE usage (
    event_id         TEXT PRIMARY KEY REFERENCES events(event_id) ON DELETE CASCADE,
    input_total      INTEGER,
    input_uncached   INTEGER,
    cache_read       INTEGER,
    cache_write      INTEGER,
    output_total     INTEGER,
    reasoning_output INTEGER,
    raw_semantics    TEXT NOT NULL,
    sample_kind      TEXT NOT NULL CHECK (sample_kind IN ('delta','cumulative')),
    quality          TEXT NOT NULL CHECK (quality IN ('observed','derived','estimated','unknown'))
) STRICT;

CREATE TABLE cursors (
    source_id      TEXT PRIMARY KEY,
    file_identity  TEXT NOT NULL,
    byte_offset    INTEGER NOT NULL CHECK (byte_offset >= 0),
    fingerprint    TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    updated_at     TEXT NOT NULL
) STRICT;
