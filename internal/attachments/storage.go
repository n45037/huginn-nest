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

// Package attachments stores uploaded files under opaque server-generated keys
// and drains the file-deletion queue.
package attachments

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	// MaxBytes is the advertised attachment_mb limit (25 MiB).
	MaxBytes = 25 << 20
	// MaxPerMessage is the protocol limit on attachments per message.
	MaxPerMessage = 10
	// MaxFilenameRunes is the protocol filename limit.
	MaxFilenameRunes = 255
	// UnattachedTTL is how long an unattached upload survives.
	UnattachedTTL = 24 * time.Hour
)

var (
	// ErrTooLarge means the uploaded file exceeds the configured limit.
	ErrTooLarge = errors.New("attachments: file is too large")
	// ErrInvalidKey means a storage key is not canonical.
	ErrInvalidKey = errors.New("attachments: invalid storage key")
)

var storageKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// IsValidStorageKey reports whether key is a canonical opaque attachment key.
func IsValidStorageKey(key string) bool {
	return storageKeyPattern.MatchString(key)
}

// Storage owns the attachment directory. Keys never include client data.
type Storage struct {
	root string
}

// NewStorage creates or opens the attachment directory with mode 0700.
func NewStorage(root string) (*Storage, error) {
	if root == "" {
		return nil, errors.New("attachments: root is required")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create attachment directory: %w", err)
	}
	// #nosec G302 -- the directory must be traversable by the server user, not world-readable.
	if err := os.Chmod(root, 0o700); err != nil {
		return nil, fmt.Errorf("restrict attachment directory: %w", err)
	}
	return &Storage{root: root}, nil
}

// Save streams reader into a new 0600 file and returns its opaque key and size.
func (s *Storage) Save(reader io.Reader, maxBytes int64) (string, int64, error) {
	if maxBytes <= 0 {
		return "", 0, errors.New("attachments: max bytes must be positive")
	}
	key, err := randomKey()
	if err != nil {
		return "", 0, err
	}
	temp, err := os.CreateTemp(s.root, ".upload-*")
	if err != nil {
		return "", 0, fmt.Errorf("create attachment temp file: %w", err)
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}

	size, err := io.Copy(temp, io.LimitReader(reader, maxBytes+1))
	if err != nil {
		cleanup()
		return "", 0, fmt.Errorf("write attachment: %w", err)
	}
	if size > maxBytes {
		cleanup()
		return "", 0, ErrTooLarge
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return "", 0, fmt.Errorf("sync attachment: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return "", 0, fmt.Errorf("close attachment: %w", err)
	}
	final := filepath.Join(s.root, key)
	if err := os.Rename(tempName, final); err != nil {
		_ = os.Remove(tempName)
		return "", 0, fmt.Errorf("finalize attachment: %w", err)
	}
	if err := os.Chmod(final, 0o600); err != nil {
		_ = os.Remove(final)
		return "", 0, fmt.Errorf("restrict attachment: %w", err)
	}
	return key, size, nil
}

// Open returns a stored file by key.
func (s *Storage) Open(key string) (*os.File, error) {
	if !storageKeyPattern.MatchString(key) {
		return nil, ErrInvalidKey
	}
	// #nosec G304 -- key is validated against storageKeyPattern and joined to the fixed root.
	file, err := os.Open(filepath.Join(s.root, key))
	if err != nil {
		return nil, err
	}
	return file, nil
}

// Delete removes a stored file. Missing files are not an error.
func (s *Storage) Delete(key string) error {
	if !storageKeyPattern.MatchString(key) {
		return ErrInvalidKey
	}
	if err := os.Remove(filepath.Join(s.root, key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func randomKey() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate attachment key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
