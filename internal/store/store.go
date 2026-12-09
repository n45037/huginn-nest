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

// Package store owns the SQLite database, schema migrations, and queries.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Registers the pure-Go SQLite driver.

	"github.com/huginn/huginn-nest/internal/id"
)

const (
	metaNestID         = "nest_id"
	metaNestName       = "name"
	metaDescription    = "description"
	metaIconURL        = "icon_url"
	metaCreatedAt      = "created_at"
	metaMetadataEdited = "metadata_edited"

	incrementalAutoVacuum = 2
)

// Options configures the SQLite store.
type Options struct {
	// Path is the database file. Its parent directory is created with 0700.
	Path string
	// MaxConns bounds the pool. SQLite allows many readers and one writer.
	MaxConns int
	// BusyTimeout is how long a connection waits for a lock.
	BusyTimeout time.Duration
}

// Store is the SQLite-backed data layer. Handlers depend on narrow interfaces
// implemented by this type rather than on database/sql directly.
type Store struct {
	db *sql.DB
}

// Nest is the immutable identity of this nest.
type Nest struct {
	ID          string
	CreatedAt   time.Time
	Name        string
	Description string
	IconURL     *string
}

// Open creates or opens the SQLite database with WAL journaling, a busy
// timeout, foreign keys, and incremental auto-vacuum. It fails when an existing
// database was created without incremental auto-vacuum.
func Open(ctx context.Context, opts Options) (*Store, error) {
	if strings.TrimSpace(opts.Path) == "" {
		return nil, errors.New("database path must not be empty")
	}
	if opts.MaxConns < 1 {
		opts.MaxConns = 4
	}
	if opts.BusyTimeout <= 0 {
		opts.BusyTimeout = 5 * time.Second
	}

	absPath, err := filepath.Abs(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	db, err := sql.Open("sqlite", dataSourceName(absPath, opts.BusyTimeout))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(opts.MaxConns)
	db.SetMaxIdleConns(opts.MaxConns)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	// The directory is 0700; keep the database and its WAL/SHM files 0600 too.
	if err := os.Chmod(absPath, 0o600); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("restrict database permissions: %w", err)
	}
	if err := verifyPragmas(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

// dataSourceName builds a SQLite URI with per-connection pragmas. Pragmas in
// the DSN apply to every pooled connection, unlike a one-off PRAGMA statement.
func dataSourceName(path string, busyTimeout time.Duration) string {
	u := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := u.Query()
	// auto_vacuum must be set before the first table is created.
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeout.Milliseconds()))
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "auto_vacuum(INCREMENTAL)")
	// Begin write transactions with the write lock held. Deferred transactions
	// that read before writing can fail to upgrade when another writer commits
	// between the read and the write; retention pruning is exactly that shape.
	q.Add("_txlock", "immediate")
	u.RawQuery = q.Encode()
	return u.String()
}

func verifyPragmas(ctx context.Context, db *sql.DB) error {
	var journalMode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		return fmt.Errorf("read journal_mode: %w", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		return fmt.Errorf("journal_mode is %q, want wal", journalMode)
	}

	var autoVacuum int
	if err := db.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&autoVacuum); err != nil {
		return fmt.Errorf("read auto_vacuum: %w", err)
	}
	if autoVacuum != incrementalAutoVacuum {
		return fmt.Errorf(
			"auto_vacuum is %d, want %d (incremental); the database was created without it, "+
				"so run VACUUM once after enabling the pragma (see docs/deployment.md)",
			autoVacuum, incrementalAutoVacuum,
		)
	}

	var foreignKeys int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return fmt.Errorf("read foreign_keys: %w", err)
	}
	if foreignKeys != 1 {
		return fmt.Errorf("foreign_keys is %d, want 1", foreignKeys)
	}

	return nil
}

// EnsureNest returns this nest's identity, creating it on first boot. The name
// and description come from configuration until a settings API owns them; they
// are refreshed on every start.
func (s *Store) EnsureNest(ctx context.Context, name, description string) (Nest, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Nest{}, errors.New("nest name must not be empty")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Nest{}, fmt.Errorf("begin nest transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	now := time.Now().UTC()
	nest := Nest{Name: name, Description: description}

	err = tx.QueryRowContext(ctx, `SELECT value FROM nest_meta WHERE key = ?`, metaNestID).Scan(&nest.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		nest.ID, err = id.New("nst")
		if err != nil {
			return Nest{}, err
		}
		if err := setMetaTx(ctx, tx, metaNestID, nest.ID, now); err != nil {
			return Nest{}, err
		}
		if err := setMetaTx(ctx, tx, metaCreatedAt, now.Format(time.RFC3339Nano), now); err != nil {
			return Nest{}, err
		}
		nest.CreatedAt = now
	case err != nil:
		return Nest{}, fmt.Errorf("read nest id: %w", err)
	}

	edited, err := getMetaTx(ctx, tx, metaMetadataEdited)
	if err != nil {
		return Nest{}, err
	}
	if edited == "1" {
		nest.Name, err = getMetaTx(ctx, tx, metaNestName)
		if err != nil {
			return Nest{}, err
		}
		nest.Description, err = getMetaTx(ctx, tx, metaDescription)
		if err != nil {
			return Nest{}, err
		}
		icon, err := getMetaTx(ctx, tx, metaIconURL)
		if err != nil {
			return Nest{}, err
		}
		if icon != "" {
			nest.IconURL = &icon
		}
	} else {
		if err := setMetaTx(ctx, tx, metaNestName, name, now); err != nil {
			return Nest{}, err
		}
		if err := setMetaTx(ctx, tx, metaDescription, description, now); err != nil {
			return Nest{}, err
		}
		icon, err := getMetaTx(ctx, tx, metaIconURL)
		if err != nil {
			return Nest{}, err
		}
		if icon != "" {
			nest.IconURL = &icon
		}
	}

	if nest.CreatedAt.IsZero() {
		var raw string
		if err := tx.QueryRowContext(ctx, `SELECT value FROM nest_meta WHERE key = ?`, metaCreatedAt).Scan(&raw); err != nil {
			return Nest{}, fmt.Errorf("read nest created_at: %w", err)
		}
		nest.CreatedAt, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return Nest{}, fmt.Errorf("parse nest created_at: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return Nest{}, fmt.Errorf("commit nest transaction: %w", err)
	}
	return nest, nil
}

// UpdateNestMetadataInput is a partial owner update of public nest metadata.
type UpdateNestMetadataInput struct {
	Name           *string
	Description    *string
	DescriptionSet bool
	IconURL        *string
	IconURLSet     bool
	Now            time.Time
}

// UpdateNestMetadata persists owner-edited public metadata. Once edited, the
// values are no longer overwritten from configuration on restart.
func (s *Store) UpdateNestMetadata(ctx context.Context, input UpdateNestMetadataInput) (Nest, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Nest{}, fmt.Errorf("begin nest metadata transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if input.Name != nil {
		if err := setMetaTx(ctx, tx, metaNestName, *input.Name, now); err != nil {
			return Nest{}, err
		}
	}
	if input.DescriptionSet {
		value := ""
		if input.Description != nil {
			value = *input.Description
		}
		if err := setMetaTx(ctx, tx, metaDescription, value, now); err != nil {
			return Nest{}, err
		}
	}
	if input.IconURLSet {
		value := ""
		if input.IconURL != nil {
			value = *input.IconURL
		}
		if err := setMetaTx(ctx, tx, metaIconURL, value, now); err != nil {
			return Nest{}, err
		}
	}
	if err := setMetaTx(ctx, tx, metaMetadataEdited, "1", now); err != nil {
		return Nest{}, err
	}
	if err := tx.Commit(); err != nil {
		return Nest{}, fmt.Errorf("commit nest metadata: %w", err)
	}
	return s.Nest(ctx)
}

// Nest returns the current persisted nest metadata.
func (s *Store) Nest(ctx context.Context) (Nest, error) {
	var nest Nest
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM nest_meta WHERE key = ?`, metaNestID).Scan(&nest.ID); err != nil {
		return Nest{}, err
	}
	var err error
	nest.Name, err = s.MetaValue(ctx, metaNestName)
	if err != nil {
		return Nest{}, err
	}
	nest.Description, err = s.MetaValue(ctx, metaDescription)
	if err != nil {
		return Nest{}, err
	}
	icon, err := s.MetaValue(ctx, metaIconURL)
	if err != nil {
		return Nest{}, err
	}
	if icon != "" {
		nest.IconURL = &icon
	}
	created, err := s.MetaValue(ctx, metaCreatedAt)
	if err != nil {
		return Nest{}, err
	}
	nest.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Nest{}, fmt.Errorf("parse nest created_at: %w", err)
	}
	return nest, nil
}

// MetaValue reads one nest_meta value. A missing key returns an empty string.
func (s *Store) MetaValue(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM nest_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read nest meta %s: %w", key, err)
	}
	return value, nil
}

func getMetaTx(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value FROM nest_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read nest meta %s: %w", key, err)
	}
	return value, nil
}

func setMetaTx(ctx context.Context, tx *sql.Tx, key, value string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO nest_meta (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, now.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("write nest meta %s: %w", key, err)
	}
	return nil
}

// Ping verifies that the database is reachable.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	return s.db.PingContext(ctx)
}

// CountUsers returns the number of registered accounts.
func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var count int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
}

// Close releases the database pool.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}
