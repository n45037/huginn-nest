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

-- Rooms, channels, and the nest owner flag. Forward-only; never edit after release.

ALTER TABLE users ADD COLUMN is_owner INTEGER NOT NULL DEFAULT 0
    CHECK (is_owner IN (0, 1));

-- Promote the earliest existing account when upgrading a nest that predates
-- the owner flag. A fresh database has no user yet; registration promotes the
-- first one.
UPDATE users
SET is_owner = 1
WHERE id = (SELECT id FROM users ORDER BY created_at, id LIMIT 1);

CREATE UNIQUE INDEX users_single_owner_idx ON users(is_owner) WHERE is_owner = 1;

CREATE TABLE rooms (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    position   INTEGER NOT NULL DEFAULT 0 CHECK (position BETWEEN 0 AND 1000),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX rooms_position_idx ON rooms(position, id);

CREATE TABLE channels (
    id               TEXT PRIMARY KEY,
    room_id          TEXT NOT NULL REFERENCES rooms(id) ON DELETE RESTRICT,
    type             TEXT NOT NULL,
    name             TEXT NOT NULL,
    topic            TEXT,
    position         INTEGER NOT NULL DEFAULT 0 CHECK (position BETWEEN 0 AND 1000),
    nsfw             INTEGER NOT NULL DEFAULT 0 CHECK (nsfw IN (0, 1)),
    slowmode_seconds INTEGER NOT NULL DEFAULT 0
        CHECK (slowmode_seconds BETWEEN 0 AND 21600),
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

CREATE INDEX channels_room_position_idx ON channels(room_id, position, id);
