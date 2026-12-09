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

-- Sandboxed Lua scripts, storage, logs, and the live-reload revision.
-- Forward-only; never edit after release.

CREATE TABLE lua_scripts (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE,
    source       TEXT NOT NULL,
    capabilities TEXT NOT NULL DEFAULT '[]',
    enabled      INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    owner_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE INDEX lua_scripts_enabled_idx ON lua_scripts(enabled, name);

CREATE TABLE lua_script_storage (
    script_id  TEXT NOT NULL REFERENCES lua_scripts(id) ON DELETE CASCADE,
    key        TEXT NOT NULL,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (script_id, key)
);

CREATE TABLE lua_script_logs (
    id         TEXT PRIMARY KEY,
    script_id  TEXT NOT NULL REFERENCES lua_scripts(id) ON DELETE CASCADE,
    level      TEXT NOT NULL,
    message    TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX lua_script_logs_script_time_idx
    ON lua_script_logs(script_id, created_at DESC);

-- Any script write bumps this counter. A running nest reloads its in-memory
-- script set when the value changes, so CLI lifecycle changes take effect
-- without a restart.
INSERT INTO nest_settings (key, value) VALUES ('lua.revision', '0');
