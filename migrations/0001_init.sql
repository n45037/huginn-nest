-- Initial nest schema. Forward-only; never edit after release.

CREATE TABLE nest_meta (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE nest_stats (
    id                INTEGER PRIMARY KEY CHECK (id = 1),
    message_count     INTEGER NOT NULL DEFAULT 0 CHECK (message_count >= 0),
    last_eviction_at  TEXT,
    last_reconcile_at TEXT,
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

INSERT INTO nest_stats (id) VALUES (1);
