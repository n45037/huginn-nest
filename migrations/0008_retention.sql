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

-- Global retention settings and transactional message counters.
-- Forward-only; never edit after release.

CREATE TABLE nest_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

INSERT INTO nest_settings (key, value) VALUES
    ('retention.enabled', 'false'),
    ('retention.max_messages', '100000'),
    ('retention.batch_size', '1000'),
    ('retention.check_interval_ms', '30000');

-- Repair the counter for databases that predate this migration.
UPDATE nest_stats
SET message_count = (SELECT COUNT(*) FROM messages),
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id = 1;

-- The counter is maintained in the same transaction as every message insert and
-- delete, including cascades from channel deletes and retention eviction.
CREATE TRIGGER messages_count_insert
AFTER INSERT ON messages
BEGIN
    UPDATE nest_stats
    SET message_count = message_count + 1,
        updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    WHERE id = 1;
END;

CREATE TRIGGER messages_count_delete
AFTER DELETE ON messages
BEGIN
    UPDATE nest_stats
    SET message_count = message_count - 1,
        updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    WHERE id = 1;
END;
