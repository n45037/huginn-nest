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
	"os"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

// BackupTo writes a consistent snapshot of the database with VACUUM INTO. The
// target must not exist; the snapshot is chmod 0600.
func (s *Store) BackupTo(ctx context.Context, path string) error {
	if path == "" {
		return errors.New("store: backup path is required")
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("store: backup target %s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: inspect backup target: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("store: vacuum into backup: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("store: restrict backup permissions: %w", err)
	}
	return nil
}

// IntegrityCheck runs PRAGMA integrity_check and returns a single "ok" value
// for a healthy database, or the reported problems.
func (s *Store) IntegrityCheck(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return nil, fmt.Errorf("store: integrity check: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	messages := make([]string, 0, 1)
	for rows.Next() {
		var message string
		if err := rows.Scan(&message); err != nil {
			return nil, fmt.Errorf("store: scan integrity check: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate integrity check: %w", err)
	}
	return messages, nil
}

// ForeignKeyCheck runs PRAGMA foreign_key_check and returns one readable line
// per violation.
func (s *Store) ForeignKeyCheck(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return nil, fmt.Errorf("store: foreign key check: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	violations := make([]string, 0)
	for rows.Next() {
		var table, parent string
		var rowID sql.NullInt64
		var foreignKeyID int
		if err := rows.Scan(&table, &rowID, &parent, &foreignKeyID); err != nil {
			return nil, fmt.Errorf("store: scan foreign key check: %w", err)
		}
		violations = append(violations, fmt.Sprintf(
			"table=%s rowid=%v parent=%s fk=%d", table, rowID.Int64, parent, foreignKeyID,
		))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate foreign key check: %w", err)
	}
	return violations, nil
}

// AppliedMigration is one row from schema_migrations.
type AppliedMigration struct {
	Version   string
	AppliedAt time.Time
}

// AppliedMigrations returns applied migrations in version order.
func (s *Store) AppliedMigrations(ctx context.Context) ([]AppliedMigration, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT version, applied_at FROM schema_migrations ORDER BY version ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("store: list migrations: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	migrations := make([]AppliedMigration, 0)
	for rows.Next() {
		var record AppliedMigration
		var appliedAt string
		if err := rows.Scan(&record.Version, &appliedAt); err != nil {
			return nil, fmt.Errorf("store: scan migration: %w", err)
		}
		record.AppliedAt, err = protocol.ParseTimestamp(appliedAt)
		if err != nil {
			return nil, fmt.Errorf("store: parse migration time: %w", err)
		}
		migrations = append(migrations, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate migrations: %w", err)
	}
	return migrations, nil
}
