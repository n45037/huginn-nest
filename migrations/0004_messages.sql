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

-- Channel messages and parsed mentions. Forward-only; never edit after release.

CREATE TABLE messages (
    id               TEXT PRIMARY KEY,
    channel_id       TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    author_id        TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    content          TEXT NOT NULL,
    embeds           TEXT NOT NULL DEFAULT '[]',
    reply_to         TEXT,
    nonce            TEXT NOT NULL,
    mention_everyone INTEGER NOT NULL DEFAULT 0 CHECK (mention_everyone IN (0, 1)),
    created_at       TEXT NOT NULL,
    edited_at        TEXT,
    UNIQUE (author_id, nonce)
);

CREATE INDEX messages_channel_order_idx ON messages(channel_id, created_at, id);
CREATE INDEX messages_author_channel_time_idx ON messages(channel_id, author_id, created_at);

CREATE TABLE message_mentions (
    message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, user_id)
);

CREATE INDEX message_mentions_user_idx ON message_mentions(user_id);
