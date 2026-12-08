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
