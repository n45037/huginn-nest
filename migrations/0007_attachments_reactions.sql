-- Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
-- Copyright (C) 2026 Artemii Fedotov (n45037)
--
-- This program is free software: you can redistribute it and/or modify
-- it under the terms of the GNU Affero General Public License as published
-- by the Free Software Foundation, either version 3 of the License, or
-- (at your option) any later version.
--
-- This program is distributed in the hope that it will be useful,
-- but WITHOUT ANY WARRANTY; without even the implied warranty of
-- MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
-- GNU Affero General Public License for more details.
--
-- You should have received a copy of the GNU Affero General Public License
-- along with this program.  If not, see <https://www.gnu.org/licenses/>.

-- Attachment metadata, reactions, and the attachment file-deletion queue.
-- Forward-only; never edit after release.

CREATE TABLE attachments (
    id           TEXT PRIMARY KEY,
    message_id   TEXT REFERENCES messages(id) ON DELETE CASCADE,
    channel_id   TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    uploader_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filename     TEXT NOT NULL CHECK (length(filename) BETWEEN 1 AND 255),
    content_type TEXT NOT NULL CHECK (length(content_type) BETWEEN 1 AND 255),
    size_bytes   INTEGER NOT NULL CHECK (size_bytes >= 0),
    storage_key  TEXT NOT NULL UNIQUE,
    width        INTEGER CHECK (width IS NULL OR width BETWEEN 1 AND 100000),
    height       INTEGER CHECK (height IS NULL OR height BETWEEN 1 AND 100000),
    created_at   TEXT NOT NULL
);

CREATE INDEX attachments_message_idx ON attachments(message_id, created_at, id);
CREATE INDEX attachments_unattached_idx ON attachments(created_at) WHERE message_id IS NULL;

CREATE TABLE reactions (
    message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (message_id, user_id, emoji)
);

CREATE INDEX reactions_message_emoji_idx ON reactions(message_id, emoji);

-- Files are never unlinked inline. Attachments, messages, and channels enqueue
-- storage keys here; the cleanup worker retries with backoff.
CREATE TABLE pending_file_deletions (
    id              TEXT PRIMARY KEY,
    storage_key     TEXT NOT NULL UNIQUE,
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TEXT NOT NULL,
    created_at      TEXT NOT NULL
);

CREATE INDEX pending_file_deletions_next_idx ON pending_file_deletions(next_attempt_at, id);
