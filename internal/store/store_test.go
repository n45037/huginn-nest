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
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/migrations"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openRawStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nest.db")
	st, err := Open(context.Background(), Options{Path: path, BusyTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st
}

func openMigratedStore(t *testing.T) *Store {
	t.Helper()
	st := openRawStore(t)
	if _, err := st.Migrate(context.Background(), migrations.FS, testLogger()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return st
}

func TestOpenCreatesDatabaseWithPragmas(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data dir")
	path := filepath.Join(dataDir, "nest.db")

	st, err := Open(context.Background(), Options{
		Path:        path,
		MaxConns:    2,
		BusyTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat database: %v", err)
	}
	if info.IsDir() {
		t.Fatal("database path is a directory")
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("database mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat data dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Errorf("data dir mode = %o, want 700", got)
	}

	var journalMode string
	if err := st.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var autoVacuum int
	if err := st.db.QueryRow("PRAGMA auto_vacuum").Scan(&autoVacuum); err != nil {
		t.Fatalf("auto_vacuum: %v", err)
	}
	if autoVacuum != incrementalAutoVacuum {
		t.Errorf("auto_vacuum = %d, want %d", autoVacuum, incrementalAutoVacuum)
	}

	var foreignKeys int
	if err := st.db.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}

	var busyTimeout int
	if err := st.db.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}
	if busyTimeout != 2000 {
		t.Errorf("busy_timeout = %d, want 2000", busyTimeout)
	}
}

func TestOpenRejectsDatabaseWithoutIncrementalAutoVacuum(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	if _, err := raw.Exec("CREATE TABLE legacy (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw: %v", err)
	}

	st, err := Open(context.Background(), Options{Path: path})
	if err == nil {
		_ = st.Close()
		t.Fatal("Open succeeded, want auto_vacuum error")
	}
	if !strings.Contains(err.Error(), "auto_vacuum") {
		t.Fatalf("error = %v, want auto_vacuum guidance", err)
	}
}

func TestMigrate(t *testing.T) {
	st := openRawStore(t)
	ctx := context.Background()

	applied, err := st.Migrate(ctx, migrations.FS, testLogger())
	if err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if applied < 1 {
		t.Fatalf("applied = %d, want at least 1", applied)
	}

	appliedAgain, err := st.Migrate(ctx, migrations.FS, testLogger())
	if err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if appliedAgain != 0 {
		t.Fatalf("second run applied = %d, want 0", appliedAgain)
	}

	for _, table := range []string{
		"nest_meta", "nest_stats", "schema_migrations",
		"users", "auth_challenges", "auth_token_families", "refresh_tokens", "auth_audit",
		"rooms", "channels",
	} {
		var name string
		err := st.db.QueryRowContext(ctx,
			"SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table,
		).Scan(&name)
		if err != nil {
			t.Errorf("table %s was not created: %v", table, err)
		}
	}

	var stats int
	if err := st.db.QueryRowContext(ctx, "SELECT count(*) FROM nest_stats WHERE id = 1").Scan(&stats); err != nil {
		t.Fatalf("count nest_stats: %v", err)
	}
	if stats != 1 {
		t.Errorf("nest_stats rows = %d, want 1", stats)
	}

	var versions int
	if err := st.db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&versions); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if versions != applied {
		t.Errorf("schema_migrations = %d, want %d", versions, applied)
	}

	var isOwnerColumns int
	if err := st.db.QueryRowContext(ctx, `
		SELECT count(*) FROM pragma_table_info('users') WHERE name = 'is_owner'
	`).Scan(&isOwnerColumns); err != nil {
		t.Fatalf("check users.is_owner: %v", err)
	}
	if isOwnerColumns != 1 {
		t.Errorf("users.is_owner columns = %d, want 1", isOwnerColumns)
	}
}

func TestEnsureNest(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	nest, err := st.EnsureNest(ctx, "  My Nest  ", "A community.")
	if err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	if !strings.HasPrefix(nest.ID, "nst_") {
		t.Errorf("nest id = %q, want nst_ prefix", nest.ID)
	}
	if nest.Name != "My Nest" {
		t.Errorf("name = %q, want trimmed name", nest.Name)
	}
	if nest.CreatedAt.IsZero() {
		t.Error("created_at is zero")
	}

	again, err := st.EnsureNest(ctx, "Renamed Nest", "Updated.")
	if err != nil {
		t.Fatalf("EnsureNest again: %v", err)
	}
	if again.ID != nest.ID {
		t.Errorf("nest id changed from %q to %q", nest.ID, again.ID)
	}
	if !again.CreatedAt.Equal(nest.CreatedAt) {
		t.Errorf("created_at changed from %s to %s", nest.CreatedAt, again.CreatedAt)
	}
	if again.Name != "Renamed Nest" {
		t.Errorf("name = %q, want Renamed Nest", again.Name)
	}
}

func TestUpdateNestMetadataSurvivesConfigRestart(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	if _, err := st.EnsureNest(ctx, "Initial", "Before."); err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	name := "Edited"
	description := "After."
	icon := "https://cdn.example.test/nest.png"
	nest, err := st.UpdateNestMetadata(ctx, UpdateNestMetadataInput{
		Name:           &name,
		Description:    &description,
		DescriptionSet: true,
		IconURL:        &icon,
		IconURLSet:     true,
	})
	if err != nil {
		t.Fatalf("UpdateNestMetadata: %v", err)
	}
	if nest.Name != name || nest.Description != description || nest.IconURL == nil || *nest.IconURL != icon {
		t.Fatalf("updated nest = %+v", nest)
	}

	again, err := st.EnsureNest(ctx, "Config Name", "Config description.")
	if err != nil {
		t.Fatalf("EnsureNest after edit: %v", err)
	}
	if again.Name != name || again.Description != description || again.IconURL == nil || *again.IconURL != icon {
		t.Fatalf("config restart overwrote edited metadata: %+v", again)
	}
	read, err := st.Nest(ctx)
	if err != nil {
		t.Fatalf("Nest: %v", err)
	}
	if read.Name != name || read.Description != description {
		t.Fatalf("Nest = %+v", read)
	}
}

func TestUpdateUserProfile(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	if _, err := st.EnsureNest(ctx, "Test Nest", "test"); err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	user := registerTestUser(t, st, testPublicKey("profile-key"), "ada")
	name := "Ada L."
	avatar := "https://cdn.example.test/ada.png"
	updated, err := st.UpdateUserProfile(ctx, user.ID, UpdateUserProfileInput{
		DisplayName: &name,
		AvatarSet:   true,
		AvatarURL:   &avatar,
	})
	if err != nil {
		t.Fatalf("UpdateUserProfile: %v", err)
	}
	if updated.DisplayName != name || updated.AvatarURL == nil || *updated.AvatarURL != avatar {
		t.Fatalf("updated user = %+v", updated)
	}
}

func TestEnsureNestPersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nest.db")
	ctx := context.Background()

	st, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := st.Migrate(ctx, migrations.FS, testLogger()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	first, err := st.EnsureNest(ctx, "Persisted Nest", "")
	if err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	st, err = Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	second, err := st.EnsureNest(ctx, "Persisted Nest", "")
	if err != nil {
		t.Fatalf("EnsureNest after reopen: %v", err)
	}
	if second.ID != first.ID {
		t.Errorf("nest id = %q, want %q", second.ID, first.ID)
	}
}

func TestEnsureNestRejectsEmptyName(t *testing.T) {
	st := openMigratedStore(t)
	if _, err := st.EnsureNest(context.Background(), "  ", ""); err == nil {
		t.Fatal("EnsureNest succeeded with an empty name")
	}
}
