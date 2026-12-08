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
