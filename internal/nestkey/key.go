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

// Package nestkey loads or creates Ed25519 keys stored as PKCS#8 files with
// restrictive permissions.
package nestkey

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Keypair is the nest's long-lived Ed25519 identity.
type Keypair struct {
	private ed25519.PrivateKey
}

// LoadOrCreate reads the PKCS#8 private key at path or generates a new one
// with mode 0600. The data directory is created with mode 0700 when missing.
func LoadOrCreate(path string) (*Keypair, error) {
	if path == "" {
		return nil, errors.New("nest key path must not be empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create key directory: %w", err)
	}

	data, err := os.ReadFile(path) //nolint:gosec // path is operator-configured, not user input.
	if err == nil {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return nil, fmt.Errorf("stat nest key: %w", statErr)
		}
		if mode := info.Mode().Perm(); mode&0o077 != 0 {
			return nil, fmt.Errorf("nest key %s must not be accessible by group or other (mode %o)", path, mode)
		}
		key, parseErr := parse(data)
		if parseErr != nil {
			return nil, fmt.Errorf("parse nest key %s: %w", path, parseErr)
		}
		return &Keypair{private: key}, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read nest key: %w", err)
	}

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate nest key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return nil, fmt.Errorf("encode nest key: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path is operator-configured.
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return LoadOrCreate(path)
		}
		return nil, fmt.Errorf("create nest key: %w", err)
	}
	if _, err := f.Write(der); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write nest key: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("sync nest key: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close nest key: %w", err)
	}

	return &Keypair{private: private}, nil
}

func parse(data []byte) (ed25519.PrivateKey, error) {
	key, err := x509.ParsePKCS8PrivateKey(data)
	if err != nil {
		return nil, err
	}
	private, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("unsupported key type %T", key)
	}
	return private, nil
}

// PublicKey returns the raw 32-byte Ed25519 public key.
func (k *Keypair) PublicKey() ed25519.PublicKey {
	public, _ := k.private.Public().(ed25519.PublicKey)
	return public
}

// Sign signs message with the Ed25519 private key.
func (k *Keypair) Sign(message []byte) []byte {
	return ed25519.Sign(k.private, message)
}

// PublicKeyBase64 returns the public key as unpadded base64url, as required by
// the protocol for nest identity keys.
func (k *Keypair) PublicKeyBase64() string {
	return base64.RawURLEncoding.EncodeToString(k.PublicKey())
}
