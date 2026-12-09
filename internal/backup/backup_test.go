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

package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), store.Options{
		Path:        filepath.Join(t.TempDir(), "nest.db"),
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
	if _, err := st.Migrate(context.Background(), migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := st.EnsureNest(context.Background(), "Backup Nest", "test"); err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	return st
}

func testDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, NestKeyName), []byte("nest-private-key"), 0o600); err != nil {
		t.Fatalf("write nest key: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, AuthKeyName), []byte("auth-private-key"), 0o600); err != nil {
		t.Fatalf("write auth key: %v", err)
	}
	attachmentDir := filepath.Join(dir, AttachmentsDir)
	if err := os.MkdirAll(attachmentDir, 0o700); err != nil {
		t.Fatalf("mkdir attachments: %v", err)
	}
	if err := os.WriteFile(filepath.Join(attachmentDir, "abcdefghijklmnop"), []byte("attachment-body"), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}
	return dir
}

func TestBackupVerifyRestore(t *testing.T) {
	st := testStore(t)
	dataDir := testDataDir(t)
	archive := filepath.Join(t.TempDir(), "nest-backup.tar.gz")

	manifest, err := Create(context.Background(), st, dataDir, archive, "v-test", "1.0.0-rc.1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if manifest.Format != FormatVersion || manifest.Version != "v-test" || manifest.SpecVersion != "1.0.0-rc.1" {
		t.Fatalf("manifest = %+v", manifest)
	}
	for _, name := range []string{DatabaseName, NestKeyName, AuthKeyName, AttachmentsDir + "/abcdefghijklmnop"} {
		if _, ok := manifest.File(name); !ok {
			t.Errorf("manifest missing %q", name)
		}
	}
	if _, err := Create(context.Background(), st, dataDir, archive, "v-test", "1.0.0-rc.1"); err == nil {
		t.Fatal("Create overwrote an existing archive")
	}
	verified, err := Verify(archive)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if len(verified.Files) != len(manifest.Files) {
		t.Fatalf("verified files = %d, want %d", len(verified.Files), len(manifest.Files))
	}
	info, err := os.Stat(archive)
	if err != nil {
		t.Fatalf("stat archive: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("archive mode = %o, want 600", info.Mode().Perm())
	}

	target := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(archive, target); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for _, name := range []string{DatabaseName, NestKeyName, AuthKeyName, AttachmentsDir + "/abcdefghijklmnop"} {
		if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(name))); err != nil {
			t.Errorf("restored %q: %v", name, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(target, NestKeyName))
	if err != nil || string(data) != "nest-private-key" {
		t.Fatalf("restored nest key = %q, %v", data, err)
	}

	restored, err := store.Open(context.Background(), store.Options{
		Path:        filepath.Join(target, DatabaseName),
		BusyTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("Open restored database: %v", err)
	}
	defer func() {
		_ = restored.Close()
	}()
	check, err := restored.IntegrityCheck(context.Background())
	if err != nil {
		t.Fatalf("IntegrityCheck: %v", err)
	}
	if len(check) != 1 || check[0] != "ok" {
		t.Fatalf("integrity = %v", check)
	}
	violations, err := restored.ForeignKeyCheck(context.Background())
	if err != nil {
		t.Fatalf("ForeignKeyCheck: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("foreign key violations = %v", violations)
	}

	if _, err := Restore(archive, target); err == nil {
		t.Fatal("Restore into a non-empty directory succeeded")
	}
}

func TestRestoreRejectsTraversal(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "bad.tar.gz")
	content := []byte("evil")
	hash := sha256.Sum256(content)
	manifest := Manifest{
		Format:      FormatVersion,
		CreatedAt:   "2026-12-09T00:00:00.000Z",
		Version:     "test",
		SpecVersion: "1.0.0-rc.1",
		Files: []File{
			{Name: DatabaseName, Size: int64(len(content)), SHA256: hex.EncodeToString(hash[:])},
			{Name: NestKeyName, Size: int64(len(content)), SHA256: hex.EncodeToString(hash[:])},
			{Name: "attachments/../../../escape", Size: int64(len(content)), SHA256: hex.EncodeToString(hash[:])},
		},
	}
	writeRawArchive(t, archive, manifest, map[string][]byte{
		DatabaseName:                  content,
		NestKeyName:                   content,
		"attachments/../../../escape": content,
	})
	if _, err := Verify(archive); err == nil {
		t.Fatal("Verify accepted a traversal entry")
	}

	goodManifest := manifest
	goodManifest.Files = manifest.Files[:2]
	writeRawArchive(t, archive, goodManifest, map[string][]byte{
		DatabaseName: content,
		NestKeyName:  []byte("different"),
	})
	if _, err := Verify(archive); err == nil {
		t.Fatal("Verify accepted a hash mismatch")
	}
}

func writeRawArchive(t *testing.T, destination string, manifest Manifest, entries map[string][]byte) {
	t.Helper()
	file, err := os.Create(destination)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	defer func() {
		_ = file.Close()
	}()
	gzipWriter := gzip.NewWriter(file)
	writer := tar.NewWriter(gzipWriter)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	write := func(name string, data []byte) {
		if err := writer.WriteHeader(&tar.Header{
			Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := writer.Write(data); err != nil {
			t.Fatalf("write entry: %v", err)
		}
	}
	write(ManifestName, raw)
	for name, data := range entries {
		write(name, data)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
}

func TestBackupRequiresNestKey(t *testing.T) {
	st := testStore(t)
	dataDir := filepath.Join(t.TempDir(), "empty")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "nest-backup.tar.gz")
	if _, err := Create(context.Background(), st, dataDir, archive, "v", "1.0.0-rc.1"); err == nil {
		t.Fatal("Create without a nest key succeeded")
	}
}
