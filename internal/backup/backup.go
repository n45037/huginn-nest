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

// Package backup creates and restores portable nest data archives. An archive
// contains a consistent SQLite snapshot, the nest and auth private keys, and
// every attachment file; treat it as a secret.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/attachments"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	// FormatVersion is the archive manifest format implemented by this build.
	FormatVersion = 1
	// ManifestName is the manifest entry inside the archive.
	ManifestName = "manifest.json"
	// DatabaseName is the SQLite snapshot entry.
	DatabaseName = "nest.db"
	// NestKeyName is the nest identity private key entry.
	NestKeyName = "nest_ed25519.key"
	// AuthKeyName is the auth signing private key entry.
	AuthKeyName = "auth_ed25519.key"
	// AttachmentsDir is the attachment directory entry prefix.
	AttachmentsDir = "attachments"

	maxManifestBytes = 1 << 20
	maxFileBytes     = 1 << 40
	maxEntries       = 1_000_000
)

// File is one hashed archive entry.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest describes one backup archive.
type Manifest struct {
	Format      int    `json:"format"`
	CreatedAt   string `json:"created_at"`
	Version     string `json:"version"`
	SpecVersion string `json:"spec_version"`
	Files       []File `json:"files"`
}

// File returns a manifest entry by archive name.
func (m Manifest) File(name string) (File, bool) {
	for _, file := range m.Files {
		if file.Name == name {
			return file, true
		}
	}
	return File{}, false
}

// Create writes a consistent backup archive containing the database snapshot,
// both private keys when present, and all attachment files. The target must not
// exist.
func Create(ctx context.Context, st *store.Store, dataDir, archivePath, version, specVersion string) (Manifest, error) {
	if st == nil {
		return Manifest{}, errors.New("backup: store is required")
	}
	if strings.TrimSpace(archivePath) == "" {
		return Manifest{}, errors.New("backup: archive path is required")
	}
	if _, err := os.Stat(archivePath); err == nil {
		return Manifest{}, fmt.Errorf("backup: target %s already exists", archivePath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, fmt.Errorf("backup: inspect target: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		return Manifest{}, fmt.Errorf("backup: create target directory: %w", err)
	}

	workDir, err := os.MkdirTemp(filepath.Dir(archivePath), ".nest-backup-*")
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: create work directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(workDir)
	}()

	snapshot := filepath.Join(workDir, DatabaseName)
	if err := st.BackupTo(ctx, snapshot); err != nil {
		return Manifest{}, err
	}

	files, err := collectFiles(workDir, dataDir)
	if err != nil {
		return Manifest{}, err
	}
	manifest := Manifest{
		Format:      FormatVersion,
		CreatedAt:   protocol.FormatTimestamp(time.Now().UTC()),
		Version:     version,
		SpecVersion: specVersion,
		Files:       files,
	}

	tempArchive := archivePath + ".tmp"
	if err := writeArchive(tempArchive, workDir, dataDir, manifest); err != nil {
		_ = os.Remove(tempArchive)
		return Manifest{}, err
	}
	if err := os.Chmod(tempArchive, 0o600); err != nil {
		_ = os.Remove(tempArchive)
		return Manifest{}, fmt.Errorf("backup: restrict archive permissions: %w", err)
	}
	if err := os.Rename(tempArchive, archivePath); err != nil {
		_ = os.Remove(tempArchive)
		return Manifest{}, fmt.Errorf("backup: finalize archive: %w", err)
	}
	return manifest, nil
}

// Verify checks the archive framing, manifest, file names, sizes, and hashes.
func Verify(archivePath string) (Manifest, error) {
	//nolint:gosec // The archive path is operator-supplied; entries are validated below.
	file, err := os.Open(archivePath)
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: open archive: %w", err)
	}
	defer func() {
		_ = file.Close()
	}()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: open gzip stream: %w", err)
	}
	defer func() {
		_ = gzipReader.Close()
	}()

	reader := tar.NewReader(gzipReader)
	manifest, err := readManifest(reader)
	if err != nil {
		return Manifest{}, err
	}
	seen := make(map[string]struct{}, len(manifest.Files))
	for _, entry := range manifest.Files {
		seen[entry.Name] = struct{}{}
	}

	found := make(map[string]File, len(manifest.Files))
	totalEntries := 1
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, fmt.Errorf("backup: read tar: %w", err)
		}
		totalEntries++
		if totalEntries > maxEntries {
			return Manifest{}, errors.New("backup: archive has too many entries")
		}
		if err := validateEntryName(header.Name); err != nil {
			return Manifest{}, err
		}
		if header.Typeflag != tar.TypeReg {
			return Manifest{}, fmt.Errorf("backup: entry %q is not a regular file", header.Name)
		}
		expected, ok := manifest.File(header.Name)
		if !ok {
			return Manifest{}, fmt.Errorf("backup: unexpected entry %q", header.Name)
		}
		if header.Size != expected.Size {
			return Manifest{}, fmt.Errorf("backup: entry %q size mismatch", header.Name)
		}
		if header.Size < 0 || header.Size > maxFileBytes {
			return Manifest{}, fmt.Errorf("backup: entry %q is too large", header.Name)
		}
		hash := sha256.New()
		written, err := io.Copy(hash, io.LimitReader(reader, header.Size))
		if err != nil {
			return Manifest{}, fmt.Errorf("backup: read entry %q: %w", header.Name, err)
		}
		if written != header.Size {
			return Manifest{}, fmt.Errorf("backup: entry %q is truncated", header.Name)
		}
		digest := hex.EncodeToString(hash.Sum(nil))
		if digest != expected.SHA256 {
			return Manifest{}, fmt.Errorf("backup: entry %q hash mismatch", header.Name)
		}
		found[header.Name] = expected
	}
	if len(found) != len(seen) {
		for name := range seen {
			if _, ok := found[name]; !ok {
				return Manifest{}, fmt.Errorf("backup: archive is missing %q", name)
			}
		}
	}
	if len(found) == 0 {
		return Manifest{}, errors.New("backup: archive is empty")
	}
	return manifest, nil
}

// Restore verifies archivePath and extracts it into target, which must not
// exist or must be an empty directory. The restore is extracted to a sibling
// temporary directory and renamed into place.
func Restore(archivePath, target string) (Manifest, error) {
	manifest, err := Verify(archivePath)
	if err != nil {
		return Manifest{}, err
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: resolve target: %w", err)
	}
	empty := false
	if info, statErr := os.Stat(target); statErr == nil {
		if !info.IsDir() {
			return Manifest{}, fmt.Errorf("backup: target %s is not a directory", target)
		}
		entries, readErr := os.ReadDir(target)
		if readErr != nil {
			return Manifest{}, fmt.Errorf("backup: read target: %w", readErr)
		}
		if len(entries) != 0 {
			return Manifest{}, fmt.Errorf("backup: target %s is not empty", target)
		}
		empty = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return Manifest{}, fmt.Errorf("backup: inspect target: %w", statErr)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return Manifest{}, fmt.Errorf("backup: create target parent: %w", err)
	}
	workDir, err := os.MkdirTemp(filepath.Dir(target), ".nest-restore-*")
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: create restore directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(workDir)
	}()

	if err := extract(archivePath, workDir, manifest); err != nil {
		return Manifest{}, err
	}
	if err := os.MkdirAll(filepath.Join(workDir, AttachmentsDir), 0o700); err != nil {
		return Manifest{}, fmt.Errorf("backup: create attachment directory: %w", err)
	}
	if empty {
		if err := os.Remove(target); err != nil {
			return Manifest{}, fmt.Errorf("backup: remove empty target: %w", err)
		}
	}
	if err := os.Rename(workDir, target); err != nil {
		return Manifest{}, fmt.Errorf("backup: finalize restore: %w", err)
	}
	return manifest, nil
}

func collectFiles(workDir, dataDir string) ([]File, error) {
	candidates := []string{
		filepath.Join(workDir, DatabaseName),
		filepath.Join(dataDir, NestKeyName),
		filepath.Join(dataDir, AuthKeyName),
	}
	files := make([]File, 0)
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			if filepath.Base(candidate) == NestKeyName {
				return nil, fmt.Errorf("backup: %s is missing", NestKeyName)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("backup: stat %s: %w", candidate, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("backup: %s is not a regular file", candidate)
		}
		name := filepath.Base(candidate)
		file, err := hashFile(candidate, name, info.Size())
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}

	attachmentDir := filepath.Join(dataDir, AttachmentsDir)
	entries, err := os.ReadDir(attachmentDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("backup: read attachments: %w", err)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !attachments.IsValidStorageKey(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("backup: stat attachment: %w", err)
		}
		file, err := hashFile(
			filepath.Join(attachmentDir, entry.Name()),
			AttachmentsDir+"/"+entry.Name(),
			info.Size(),
		)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

func hashFile(fullPath, name string, size int64) (File, error) {
	//nolint:gosec // The path is built from the operator data directory and a validated entry name.
	file, err := os.Open(fullPath)
	if err != nil {
		return File{}, fmt.Errorf("backup: open %s: %w", name, err)
	}
	defer func() {
		_ = file.Close()
	}()
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(file, size))
	if err != nil {
		return File{}, fmt.Errorf("backup: hash %s: %w", name, err)
	}
	if written != size {
		return File{}, fmt.Errorf("backup: %s changed while reading", name)
	}
	return File{Name: name, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func writeArchive(archivePath, workDir, dataDir string, manifest Manifest) error {
	//nolint:gosec // The archive path is operator-supplied and created with explicit 0600 mode.
	file, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("backup: create archive: %w", err)
	}
	cleanup := func() {
		_ = file.Close()
	}
	gzipWriter := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gzipWriter)

	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		cleanup()
		return fmt.Errorf("backup: marshal manifest: %w", err)
	}
	if err := writeTarBytes(tarWriter, ManifestName, manifestJSON); err != nil {
		cleanup()
		return err
	}
	for _, entry := range manifest.Files {
		var source string
		switch {
		case entry.Name == DatabaseName:
			source = filepath.Join(workDir, DatabaseName)
		case entry.Name == NestKeyName || entry.Name == AuthKeyName:
			source = filepath.Join(dataDir, entry.Name)
		case strings.HasPrefix(entry.Name, AttachmentsDir+"/"):
			source = filepath.Join(dataDir, filepath.FromSlash(entry.Name))
		default:
			return fmt.Errorf("backup: invalid entry %q", entry.Name)
		}
		if err := writeTarFile(tarWriter, entry, source); err != nil {
			cleanup()
			return err
		}
	}
	if err := tarWriter.Close(); err != nil {
		cleanup()
		return fmt.Errorf("backup: close tar: %w", err)
	}
	if err := gzipWriter.Close(); err != nil {
		cleanup()
		return fmt.Errorf("backup: close gzip: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("backup: close archive: %w", err)
	}
	return nil
}

func writeTarBytes(writer *tar.Writer, name string, data []byte) error {
	header := &tar.Header{
		Name:     name,
		Mode:     0o600,
		Size:     int64(len(data)),
		ModTime:  time.Now().UTC(),
		Typeflag: tar.TypeReg,
	}
	if err := writer.WriteHeader(header); err != nil {
		return fmt.Errorf("backup: write %s header: %w", name, err)
	}
	if _, err := writer.Write(data); err != nil {
		return fmt.Errorf("backup: write %s: %w", name, err)
	}
	return nil
}

func writeTarFile(writer *tar.Writer, entry File, source string) error {
	//nolint:gosec // The source is the validated database, key, or attachment file.
	file, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("backup: open %s: %w", entry.Name, err)
	}
	defer func() {
		_ = file.Close()
	}()
	header := &tar.Header{
		Name:     entry.Name,
		Mode:     0o600,
		Size:     entry.Size,
		ModTime:  time.Now().UTC(),
		Typeflag: tar.TypeReg,
	}
	if err := writer.WriteHeader(header); err != nil {
		return fmt.Errorf("backup: write %s header: %w", entry.Name, err)
	}
	written, err := io.Copy(writer, io.LimitReader(file, entry.Size))
	if err != nil {
		return fmt.Errorf("backup: write %s: %w", entry.Name, err)
	}
	if written != entry.Size {
		return fmt.Errorf("backup: %s changed while archiving", entry.Name)
	}
	return nil
}

func readManifest(reader *tar.Reader) (Manifest, error) {
	header, err := reader.Next()
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: read manifest header: %w", err)
	}
	if header.Name != ManifestName || header.Typeflag != tar.TypeReg || header.Size > maxManifestBytes {
		return Manifest{}, errors.New("backup: manifest must be the first regular entry")
	}
	raw, err := io.ReadAll(io.LimitReader(reader, maxManifestBytes))
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: read manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("backup: parse manifest: %w", err)
	}
	if manifest.Format != FormatVersion {
		return Manifest{}, fmt.Errorf("backup: unsupported format %d", manifest.Format)
	}
	if len(manifest.Files) == 0 {
		return Manifest{}, errors.New("backup: manifest has no files")
	}
	seen := make(map[string]struct{}, len(manifest.Files))
	for _, entry := range manifest.Files {
		if err := validateEntryName(entry.Name); err != nil {
			return Manifest{}, err
		}
		if _, ok := seen[entry.Name]; ok {
			return Manifest{}, fmt.Errorf("backup: duplicate manifest entry %q", entry.Name)
		}
		seen[entry.Name] = struct{}{}
	}
	if _, ok := seen[NestKeyName]; !ok {
		return Manifest{}, fmt.Errorf("backup: manifest is missing %s", NestKeyName)
	}
	if _, ok := seen[DatabaseName]; !ok {
		return Manifest{}, fmt.Errorf("backup: manifest is missing %s", DatabaseName)
	}
	return manifest, nil
}

func validateEntryName(name string) error {
	if name == ManifestName || name == DatabaseName || name == NestKeyName || name == AuthKeyName {
		return nil
	}
	if strings.HasPrefix(name, AttachmentsDir+"/") {
		key := strings.TrimPrefix(name, AttachmentsDir+"/")
		if attachments.IsValidStorageKey(key) {
			return nil
		}
		return fmt.Errorf("backup: invalid attachment entry %q", name)
	}
	return fmt.Errorf("backup: invalid entry name %q", name)
}

func extract(archivePath, destination string, manifest Manifest) error {
	//nolint:gosec // The archive path is operator-supplied; entries are validated below.
	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("backup: open archive: %w", err)
	}
	defer func() {
		_ = file.Close()
	}()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("backup: open gzip stream: %w", err)
	}
	defer func() {
		_ = gzipReader.Close()
	}()
	reader := tar.NewReader(gzipReader)
	if _, err := readManifest(reader); err != nil {
		return err
	}
	found := make(map[string]struct{}, len(manifest.Files))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("backup: read tar: %w", err)
		}
		if err := validateEntryName(header.Name); err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg {
			return fmt.Errorf("backup: entry %q is not a regular file", header.Name)
		}
		expected, ok := manifest.File(header.Name)
		if !ok || header.Size != expected.Size || header.Size < 0 || header.Size > maxFileBytes {
			return fmt.Errorf("backup: entry %q does not match the manifest", header.Name)
		}
		relative := filepath.FromSlash(header.Name)
		fullPath := filepath.Join(destination, relative)
		if !strings.HasPrefix(fullPath, destination+string(os.PathSeparator)) {
			return fmt.Errorf("backup: entry %q escapes the destination", header.Name)
		}
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
			return fmt.Errorf("backup: create entry directory: %w", err)
		}
		//nolint:gosec // fullPath is validated to stay inside the restore destination.
		output, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("backup: create %s: %w", header.Name, err)
		}
		hash := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(output, hash), io.LimitReader(reader, header.Size))
		closeErr := output.Close()
		if copyErr != nil {
			return fmt.Errorf("backup: extract %s: %w", header.Name, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("backup: close %s: %w", header.Name, closeErr)
		}
		if written != header.Size || hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
			return fmt.Errorf("backup: entry %q failed verification", header.Name)
		}
		found[header.Name] = struct{}{}
	}
	if len(found) != len(manifest.Files) {
		return errors.New("backup: archive is missing entries")
	}
	return nil
}
