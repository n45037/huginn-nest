// Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
// Copyright (C) 2026 Artemii Fedotov (n45037)
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/protocol"
)

const (
	luaScriptColumns = `id, name, source, capabilities, enabled, owner_id, created_at, updated_at`
	luaLogRetention  = 1000
)

// ErrLuaScriptNameTaken is returned when a script name is already in use.
var ErrLuaScriptNameTaken = errors.New("store: lua script name already taken")

// LuaScript is one operator-installed script. Capabilities is a canonical JSON
// array; the lua package parses and validates it.
type LuaScript struct {
	ID           string
	Name         string
	Source       string
	Capabilities string
	Enabled      bool
	OwnerID      string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// LuaLog is one persisted script log line.
type LuaLog struct {
	ID        string
	ScriptID  string
	Level     string
	Message   string
	CreatedAt time.Time
}

// CreateLuaScript inserts a script and bumps the reload revision.
func (s *Store) CreateLuaScript(ctx context.Context, script LuaScript) (LuaScript, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return LuaScript{}, fmt.Errorf("begin create lua script: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO lua_scripts (id, name, source, capabilities, enabled, owner_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`,
		script.ID,
		script.Name,
		script.Source,
		script.Capabilities,
		boolInt(script.Enabled),
		script.OwnerID,
		protocol.FormatTimestamp(script.CreatedAt),
		protocol.FormatTimestamp(script.UpdatedAt),
	); err != nil {
		if isUniqueConstraint(err) {
			return LuaScript{}, ErrLuaScriptNameTaken
		}
		return LuaScript{}, fmt.Errorf("insert lua script: %w", err)
	}
	if err := bumpLuaRevisionTx(ctx, tx); err != nil {
		return LuaScript{}, err
	}
	if err := tx.Commit(); err != nil {
		return LuaScript{}, fmt.Errorf("commit lua script: %w", err)
	}
	return script, nil
}

// ListLuaScripts returns every script ordered by name.
func (s *Store) ListLuaScripts(ctx context.Context) ([]LuaScript, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+luaScriptColumns+`
		FROM lua_scripts
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list lua scripts: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	scripts := make([]LuaScript, 0)
	for rows.Next() {
		script, err := scanLuaScript(rows)
		if err != nil {
			return nil, err
		}
		scripts = append(scripts, script)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lua scripts: %w", err)
	}
	return scripts, nil
}

// EnabledLuaScripts returns enabled scripts ordered by name.
func (s *Store) EnabledLuaScripts(ctx context.Context) ([]LuaScript, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+luaScriptColumns+`
		FROM lua_scripts
		WHERE enabled = 1
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list enabled lua scripts: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	scripts := make([]LuaScript, 0)
	for rows.Next() {
		script, err := scanLuaScript(rows)
		if err != nil {
			return nil, err
		}
		scripts = append(scripts, script)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate enabled lua scripts: %w", err)
	}
	return scripts, nil
}

// LuaScriptByID returns one script or ErrNotFound.
func (s *Store) LuaScriptByID(ctx context.Context, scriptID string) (LuaScript, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+luaScriptColumns+` FROM lua_scripts WHERE id = ?
	`, scriptID)
	return scanLuaScript(row)
}

// LuaScriptByName returns one script by unique name or ErrNotFound.
func (s *Store) LuaScriptByName(ctx context.Context, name string) (LuaScript, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+luaScriptColumns+` FROM lua_scripts WHERE name = ?
	`, name)
	return scanLuaScript(row)
}

// SetLuaScriptEnabled flips the enabled flag and bumps the reload revision.
func (s *Store) SetLuaScriptEnabled(ctx context.Context, scriptID string, enabled bool, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin enable lua script: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx, `
		UPDATE lua_scripts
		SET enabled = ?, updated_at = ?
		WHERE id = ?
	`, boolInt(enabled), protocol.FormatTimestamp(now), scriptID)
	if err != nil {
		return fmt.Errorf("update lua script: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("lua script rows affected: %w", err)
	}
	if affected != 1 {
		return ErrNotFound
	}
	if err := bumpLuaRevisionTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit enable lua script: %w", err)
	}
	return nil
}

// DeleteLuaScript removes a script and its storage/logs, then bumps the
// reload revision.
func (s *Store) DeleteLuaScript(ctx context.Context, scriptID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete lua script: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx, `DELETE FROM lua_scripts WHERE id = ?`, scriptID)
	if err != nil {
		return fmt.Errorf("delete lua script: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("lua script rows affected: %w", err)
	}
	if affected != 1 {
		return ErrNotFound
	}
	if err := bumpLuaRevisionTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete lua script: %w", err)
	}
	return nil
}

// LuaRevision returns the current script revision used for live reload.
func (s *Store) LuaRevision(ctx context.Context) (int64, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM nest_settings WHERE key = 'lua.revision'`).Scan(&raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("read lua revision: %w", err)
	}
	revision, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse lua revision %q: %w", raw, err)
	}
	return revision, nil
}

// LuaStorage returns a script's key/value storage.
func (s *Store) LuaStorage(ctx context.Context, scriptID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, value FROM lua_script_storage WHERE script_id = ? ORDER BY key ASC
	`, scriptID)
	if err != nil {
		return nil, fmt.Errorf("read lua storage: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	values := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("scan lua storage: %w", err)
		}
		values[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lua storage: %w", err)
	}
	return values, nil
}

// SetLuaStorage upserts one storage entry.
func (s *Store) SetLuaStorage(ctx context.Context, scriptID, key, value string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO lua_script_storage (script_id, key, value, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(script_id, key) DO UPDATE SET
			value = excluded.value,
			updated_at = excluded.updated_at
	`, scriptID, key, value, protocol.FormatTimestamp(now))
	if err != nil {
		return fmt.Errorf("write lua storage: %w", err)
	}
	return nil
}

// AppendLuaLog stores one log line and trims the per-script history.
func (s *Store) AppendLuaLog(ctx context.Context, scriptID, level, message string, now time.Time) error {
	logID, err := id.New("lgl")
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin lua log: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO lua_script_logs (id, script_id, level, message, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, logID, scriptID, level, message, protocol.FormatTimestamp(now)); err != nil {
		return fmt.Errorf("insert lua log: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM lua_script_logs
		WHERE script_id = ? AND id NOT IN (
			SELECT id FROM lua_script_logs
			WHERE script_id = ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		)
	`, scriptID, scriptID, luaLogRetention); err != nil {
		return fmt.Errorf("trim lua logs: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit lua log: %w", err)
	}
	return nil
}

// ListLuaLogs returns the newest log lines for a script, newest first.
func (s *Store) ListLuaLogs(ctx context.Context, scriptID string, limit int) ([]LuaLog, error) {
	if limit < 1 {
		limit = 50
	}
	if limit > luaLogRetention {
		limit = luaLogRetention
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, script_id, level, message, created_at
		FROM lua_script_logs
		WHERE script_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, scriptID, limit)
	if err != nil {
		return nil, fmt.Errorf("list lua logs: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	logs := make([]LuaLog, 0, limit)
	for rows.Next() {
		var entry LuaLog
		var createdAt string
		if err := rows.Scan(&entry.ID, &entry.ScriptID, &entry.Level, &entry.Message, &createdAt); err != nil {
			return nil, fmt.Errorf("scan lua log: %w", err)
		}
		entry.CreatedAt, err = protocol.ParseTimestamp(createdAt)
		if err != nil {
			return nil, fmt.Errorf("parse lua log time: %w", err)
		}
		logs = append(logs, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lua logs: %w", err)
	}
	return logs, nil
}

// FirstOwner returns the earliest owner account, used as the default script
// owner for operator CLI commands.
func (s *Store) FirstOwner(ctx context.Context) (User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+userColumns+`
		FROM users u
		WHERE u.is_owner = 1
		ORDER BY u.created_at ASC, u.id ASC
		LIMIT 1
	`)
	user, err := scanUser(row)
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// CountLuaScripts returns the installed script count.
func (s *Store) CountLuaScripts(ctx context.Context) (int64, error) {
	var count int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM lua_scripts`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count lua scripts: %w", err)
	}
	return count, nil
}

func scanLuaScript(scanner interface {
	Scan(dest ...any) error
}) (LuaScript, error) {
	var script LuaScript
	var enabled int
	var createdAt, updatedAt string
	err := scanner.Scan(
		&script.ID,
		&script.Name,
		&script.Source,
		&script.Capabilities,
		&enabled,
		&script.OwnerID,
		&createdAt,
		&updatedAt,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return LuaScript{}, ErrNotFound
	case err != nil:
		return LuaScript{}, fmt.Errorf("scan lua script: %w", err)
	}
	script.Enabled = enabled == 1
	script.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return LuaScript{}, fmt.Errorf("parse lua script created_at: %w", err)
	}
	script.UpdatedAt, err = protocol.ParseTimestamp(updatedAt)
	if err != nil {
		return LuaScript{}, fmt.Errorf("parse lua script updated_at: %w", err)
	}
	return script, nil
}

func bumpLuaRevisionTx(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE nest_settings
		SET value = CAST(CAST(value AS INTEGER) + 1 AS TEXT),
		    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		WHERE key = 'lua.revision'
	`)
	if err != nil {
		return fmt.Errorf("bump lua revision: %w", err)
	}
	return nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func isUniqueConstraint(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}
