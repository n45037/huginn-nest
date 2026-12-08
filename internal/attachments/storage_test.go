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

package attachments

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestStorageSaveOpenDelete(t *testing.T) {
	storage, err := NewStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	key, size, err := storage.Save(strings.NewReader("hello"), 16)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if size != 5 || !storageKeyPattern.MatchString(key) {
		t.Fatalf("size/key = %d/%q", size, key)
	}

	file, err := storage.Open(key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil || string(data) != "hello" {
		t.Fatalf("read = %q, %v", data, err)
	}
	info, err := os.Stat(storage.root + string(os.PathSeparator) + key)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", info.Mode().Perm())
	}

	if err := storage.Delete(key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := storage.Open(key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open after delete = %v, want not exist", err)
	}
	if err := storage.Delete(key); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
}

func TestStorageLimitsAndKeys(t *testing.T) {
	storage, err := NewStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, _, err := storage.Save(strings.NewReader("0123456789"), 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Save oversized = %v, want ErrTooLarge", err)
	}
	if _, _, err := storage.Save(failingReader{}, 16); err == nil {
		t.Fatal("Save accepted a failing reader")
	}

	for _, key := range []string{"../escape", "", "short", "contains/slash", strings.Repeat("a", 129)} {
		if _, err := storage.Open(key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Open(%q) = %v, want ErrInvalidKey", key, err)
		}
		if err := storage.Delete(key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Delete(%q) = %v, want ErrInvalidKey", key, err)
		}
	}
}
