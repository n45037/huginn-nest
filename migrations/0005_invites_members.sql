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

-- Invites and the per-nest member profile. Forward-only; never edit after release.

-- Only the SHA-256 hash of an invite code is stored. The raw code exists only
-- in the creation output and in the registering client's request.
CREATE TABLE invites (
    id         TEXT PRIMARY KEY,
    code_hash  BLOB NOT NULL UNIQUE,
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT,
    max_uses   INTEGER NOT NULL DEFAULT 1 CHECK (max_uses >= 0),
    uses       INTEGER NOT NULL DEFAULT 0 CHECK (uses >= 0),
    revoked_at TEXT,
    CHECK (max_uses = 0 OR uses <= max_uses)
);

CREATE INDEX invites_created_at_idx ON invites(created_at, id);
CREATE INDEX invites_expires_at_idx ON invites(expires_at);

-- Member profile fields from the pinned Member schema. Nicknames are optional;
-- moderation timeout is stored now and set by N07.
ALTER TABLE users ADD COLUMN nickname TEXT
    CHECK (nickname IS NULL OR (length(trim(nickname)) BETWEEN 1 AND 64));
ALTER TABLE users ADD COLUMN timeout_until TEXT;
