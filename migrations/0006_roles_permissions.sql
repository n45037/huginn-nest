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

-- Roles, member assignments, channel overwrites, and the internal audit log.
-- Forward-only; never edit after release.

-- Permissions are decimal text so the full unsigned 64-bit range survives
-- SQLite's signed 64-bit INTEGER.
CREATE TABLE roles (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 100),
    color       TEXT CHECK (
        color IS NULL OR color GLOB
        '#[0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f]'
    ),
    permissions TEXT NOT NULL DEFAULT '0',
    position    INTEGER NOT NULL DEFAULT 0 CHECK (position BETWEEN 0 AND 1000),
    hoist       INTEGER NOT NULL DEFAULT 0 CHECK (hoist IN (0, 1)),
    mentionable INTEGER NOT NULL DEFAULT 0 CHECK (mentionable IN (0, 1)),
    is_default  INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);

CREATE UNIQUE INDEX roles_single_default_idx ON roles(is_default) WHERE is_default = 1;
CREATE INDEX roles_position_idx ON roles(position DESC, id);

-- The default @everyone role. Position 0 is the lowest; it is implicit for every
-- member and cannot be assigned or deleted. The baseline is VIEW_CHANNEL |
-- SEND_MESSAGES (3), matching the pre-N07 permission stub.
INSERT INTO roles (
    id, name, color, permissions, position, hoist, mentionable, is_default,
    created_at, updated_at
) VALUES (
    'role_01ARZ3NDEKTSV4RRFFQ69G5FAV', '@everyone', NULL, '3', 0, 0, 0, 1,
    strftime('%Y-%m-%dT%H:%M:%fZ', 'now'),
    strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
);

CREATE TABLE member_roles (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id TEXT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);

CREATE INDEX member_roles_role_id_idx ON member_roles(role_id);

-- Channel overwrites. There is no wire surface yet; the resolver consumes these
-- rows and tests insert them through store methods.
CREATE TABLE channel_role_overwrites (
    channel_id TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    role_id    TEXT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    allow      TEXT NOT NULL DEFAULT '0',
    deny       TEXT NOT NULL DEFAULT '0',
    PRIMARY KEY (channel_id, role_id)
);

CREATE TABLE channel_member_overwrites (
    channel_id TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    allow      TEXT NOT NULL DEFAULT '0',
    deny       TEXT NOT NULL DEFAULT '0',
    PRIMARY KEY (channel_id, user_id)
);

-- Internal audit trail. No HTTP surface exists in the pinned contract.
CREATE TABLE audit_log (
    id          TEXT PRIMARY KEY,
    actor_id    TEXT REFERENCES users(id) ON DELETE SET NULL,
    action      TEXT NOT NULL,
    target_type TEXT,
    target_id   TEXT,
    metadata    TEXT,
    created_at  TEXT NOT NULL
);

CREATE INDEX audit_log_created_at_idx ON audit_log(created_at DESC, id);
CREATE INDEX audit_log_actor_id_idx ON audit_log(actor_id);
