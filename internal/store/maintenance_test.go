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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMaintenanceChecksAndBackup(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	if _, err := st.EnsureNest(ctx, "Test Nest", "test"); err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}

	migrations, err := st.AppliedMigrations(ctx)
	if err != nil {
		t.Fatalf("AppliedMigrations: %v", err)
	}
	if len(migrations) != 9 || migrations[0].Version != "0001_init" ||
		migrations[len(migrations)-1].Version != "0009_lua" {
		t.Fatalf("migrations = %+v", migrations)
	}

	integrity, err := st.IntegrityCheck(ctx)
	if err != nil {
		t.Fatalf("IntegrityCheck: %v", err)
	}
	if len(integrity) != 1 || integrity[0] != "ok" {
		t.Fatalf("integrity = %v", integrity)
	}
	violations, err := st.ForeignKeyCheck(ctx)
	if err != nil {
		t.Fatalf("ForeignKeyCheck: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("foreign keys = %v", violations)
	}

	backupPath := filepath.Join(t.TempDir(), "snapshot.db")
	if err := st.BackupTo(ctx, backupPath); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	info, err := os.Stat(backupPath)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %o", info.Mode().Perm())
	}
	if err := st.BackupTo(ctx, backupPath); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second BackupTo = %v", err)
	}

	copyStore, err := Open(ctx, Options{Path: backupPath, BusyTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("Open snapshot: %v", err)
	}
	defer func() {
		_ = copyStore.Close()
	}()
	var nestID string
	if err := copyStore.db.QueryRowContext(ctx, `SELECT value FROM nest_meta WHERE key = 'nest_id'`).Scan(&nestID); err != nil {
		t.Fatalf("read snapshot nest id: %v", err)
	}
	if !strings.HasPrefix(nestID, "nst_") {
		t.Fatalf("snapshot nest id = %q", nestID)
	}
}
