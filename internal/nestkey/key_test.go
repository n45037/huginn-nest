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

package nestkey

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "nest_ed25519.key")

	first, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if len(first.PublicKey()) != ed25519.PublicKeySize {
		t.Fatalf("public key length = %d, want %d", len(first.PublicKey()), ed25519.PublicKeySize)
	}
	if first.PublicKeyBase64() == "" {
		t.Error("public key base64 is empty")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("key mode = %o, want 600", got)
	}

	second, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate again: %v", err)
	}
	if first.PublicKeyBase64() != second.PublicKeyBase64() {
		t.Error("reloaded key differs from the original")
	}
}

func TestSign(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth_ed25519.key")
	keypair, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}

	message := []byte("HUGINN-AUTH-V1\nnst_test\nchallenge")
	signature := keypair.Sign(message)
	if !ed25519.Verify(keypair.PublicKey(), message, signature) {
		t.Fatal("signature does not verify")
	}
	if ed25519.Verify(keypair.PublicKey(), []byte("other"), signature) {
		t.Fatal("signature verified for different bytes")
	}
}

func TestLoadOrCreateRejectsPermissiveMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nest_ed25519.key")
	if _, err := LoadOrCreate(path); err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if _, err := LoadOrCreate(path); err == nil {
		t.Fatal("LoadOrCreate accepted a world-readable key")
	}
}

func TestLoadOrCreateRejectsCorruptKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nest_ed25519.key")
	if err := os.WriteFile(path, []byte("not a key"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}

	if _, err := LoadOrCreate(path); err == nil {
		t.Fatal("LoadOrCreate accepted a corrupt key")
	}
}
