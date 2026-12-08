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

-- Identity and authentication schema. Forward-only; never edit after release.

CREATE TABLE users (
    id           TEXT PRIMARY KEY,
    public_key   TEXT NOT NULL UNIQUE,
    username     TEXT NOT NULL UNIQUE CHECK (username = lower(username)),
    display_name TEXT NOT NULL,
    avatar_url   TEXT,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    banned_until TEXT
);

CREATE INDEX users_created_at_idx ON users(created_at);

CREATE TABLE auth_challenges (
    challenge   TEXT PRIMARY KEY,
    public_key  TEXT NOT NULL,
    nest_id     TEXT NOT NULL,
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL,
    consumed_at TEXT
);

CREATE INDEX auth_challenges_expires_at_idx ON auth_challenges(expires_at);
CREATE INDEX auth_challenges_public_key_idx ON auth_challenges(public_key);

CREATE TABLE auth_token_families (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at     TEXT NOT NULL,
    last_used_at   TEXT NOT NULL,
    revoked_at     TEXT,
    revoked_reason TEXT
);

CREATE INDEX auth_token_families_user_id_idx ON auth_token_families(user_id);

CREATE TABLE refresh_tokens (
    id             TEXT PRIMARY KEY,
    family_id      TEXT NOT NULL REFERENCES auth_token_families(id) ON DELETE CASCADE,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash     BLOB NOT NULL UNIQUE,
    created_at     TEXT NOT NULL,
    expires_at     TEXT NOT NULL,
    revoked_at     TEXT,
    revoked_reason TEXT,
    rotated_from   TEXT REFERENCES refresh_tokens(id) ON DELETE SET NULL
);

CREATE INDEX refresh_tokens_family_id_idx ON refresh_tokens(family_id);
CREATE INDEX refresh_tokens_user_id_idx ON refresh_tokens(user_id);

CREATE TABLE auth_audit (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    event      TEXT NOT NULL,
    outcome    TEXT NOT NULL,
    user_id    TEXT,
    request_id TEXT,
    detail     TEXT,
    created_at TEXT NOT NULL
);

CREATE INDEX auth_audit_created_at_idx ON auth_audit(created_at);
