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

package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/huginn/huginn-nest/internal/backup"
	"github.com/huginn/huginn-nest/internal/config"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/internal/version"
	"github.com/huginn/huginn-nest/migrations"
)

const backupUsage = `usage:
  nest backup <archive.tar.gz>
  nest restore <archive.tar.gz> --into <data-dir>
  nest db status
  nest db integrity`

func runBackup(archivePath string) int {
	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	if _, err := os.Stat(cfg.DatabasePath()); err != nil {
		fmt.Fprintf(os.Stderr, "nest backup: database not initialized at %s\n", cfg.DatabasePath())
		return 1
	}
	// Backups must not apply migrations as a side effect; the running server
	// owns schema changes.
	st, code := openCLIStoreRaw(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	manifest, err := backup.Create(
		context.Background(),
		st,
		cfg.DataDir,
		archivePath,
		version.Version,
		version.SpecVersion,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest backup: %v\n", err)
		return 1
	}
	var total int64
	for _, file := range manifest.Files {
		total += file.Size
	}
	fmt.Printf("archive %s\n", archivePath)
	fmt.Printf("format %d\n", manifest.Format)
	fmt.Printf("created_at %s\n", manifest.CreatedAt)
	fmt.Printf("version %s\n", manifest.Version)
	fmt.Printf("spec_version %s\n", manifest.SpecVersion)
	fmt.Printf("files %d\n", len(manifest.Files))
	fmt.Printf("bytes %d\n", total)
	fmt.Fprintln(os.Stderr, "nest backup: the archive contains private keys and attachments; store it as a secret")
	return 0
}

func runRestore(args []string) int {
	archive := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		archive = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("nest restore", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	into := fs.String("into", "", "empty or non-existent target data directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if archive == "" && fs.NArg() == 1 {
		archive = fs.Arg(0)
	} else if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest restore: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if archive == "" {
		fmt.Fprintln(os.Stderr, "nest restore: exactly one archive path is required")
		return 2
	}
	if strings.TrimSpace(*into) == "" {
		fmt.Fprintln(os.Stderr, "nest restore: --into is required")
		return 2
	}
	manifest, err := backup.Restore(archive, *into)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest restore: %v\n", err)
		return 1
	}
	fmt.Printf("restored %s\n", *into)
	fmt.Printf("created_at %s\n", manifest.CreatedAt)
	fmt.Printf("version %s\n", manifest.Version)
	fmt.Printf("spec_version %s\n", manifest.SpecVersion)
	fmt.Printf("files %d\n", len(manifest.Files))
	fmt.Fprintln(os.Stderr, "nest restore: start the nest with this data directory; it will run pending migrations")
	return 0
}

func dbCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, backupUsage)
		return 2
	}
	switch args[0] {
	case "status":
		return dbStatus(args[1:])
	case "integrity":
		return dbIntegrity(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "nest db: unknown command %q\n%s\n", args[0], backupUsage)
		return 2
	}
}

func dbStatus(args []string) int {
	if len(args) != 0 {
		fmt.Fprintf(os.Stderr, "nest db status: unexpected arguments: %v\n", args)
		return 2
	}
	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	if _, err := os.Stat(cfg.DatabasePath()); err != nil {
		fmt.Fprintf(os.Stderr, "nest db status: database not initialized at %s\n", cfg.DatabasePath())
		return 1
	}
	st, code := openCLIStoreRaw(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	applied, err := st.AppliedMigrations(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest db status: %v\n", err)
		return 1
	}
	appliedByVersion := make(map[string]string, len(applied))
	for _, record := range applied {
		appliedByVersion[record.Version] = protocol.FormatTimestamp(record.AppliedAt)
	}
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest db status: %v\n", err)
		return 1
	}
	sort.Strings(files)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "VERSION\tSTATUS\tAPPLIED_AT")
	pending := 0
	for _, name := range files {
		versionName := strings.TrimSuffix(filepath.Base(name), ".sql")
		appliedAt, ok := appliedByVersion[versionName]
		if !ok {
			pending++
			_, _ = fmt.Fprintf(w, "%s\tpending\t-\n", versionName)
			continue
		}
		_, _ = fmt.Fprintf(w, "%s\tapplied\t%s\n", versionName, appliedAt)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "nest db status: %v\n", err)
		return 1
	}
	if pending > 0 {
		fmt.Printf("pending %d\n", pending)
	}
	return 0
}

func dbIntegrity(args []string) int {
	if len(args) != 0 {
		fmt.Fprintf(os.Stderr, "nest db integrity: unexpected arguments: %v\n", args)
		return 2
	}
	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	if _, err := os.Stat(cfg.DatabasePath()); err != nil {
		fmt.Fprintf(os.Stderr, "nest db integrity: database not initialized at %s\n", cfg.DatabasePath())
		return 1
	}
	st, code := openCLIStoreRaw(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	violations, err := st.IntegrityCheck(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest db integrity: %v\n", err)
		return 1
	}
	if len(violations) != 1 || violations[0] != "ok" {
		fmt.Fprintln(os.Stderr, "nest db integrity: integrity check failed")
		for _, violation := range violations {
			fmt.Fprintf(os.Stderr, "  %s\n", violation)
		}
		return 1
	}
	foreignKeys, err := st.ForeignKeyCheck(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest db integrity: %v\n", err)
		return 1
	}
	if len(foreignKeys) != 0 {
		fmt.Fprintln(os.Stderr, "nest db integrity: foreign key violations")
		for _, violation := range foreignKeys {
			fmt.Fprintf(os.Stderr, "  %s\n", violation)
		}
		return 1
	}
	fmt.Println("integrity ok")
	fmt.Println("foreign_keys ok")
	return 0
}

func openCLIStoreRaw(cfg config.Config) (*store.Store, int) {
	st, err := store.Open(context.Background(), store.Options{
		Path:        cfg.DatabasePath(),
		MaxConns:    cfg.DBMaxConns,
		BusyTimeout: cfg.DBBusyTimeout.Std(),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: database unavailable: %v\n", err)
		return nil, 1
	}
	return st, 0
}
