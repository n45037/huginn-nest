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
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/huginn/huginn-nest/internal/config"
	"github.com/huginn/huginn-nest/internal/flock"
	"github.com/huginn/huginn-nest/internal/logging"
	"github.com/huginn/huginn-nest/internal/nestkey"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

const flockUsage = `usage:
  nest flock register --url https://flock.example.com
  nest flock update   --url https://flock.example.com
  nest flock delete   --url https://flock.example.com
  nest flock status   --url https://flock.example.com`

func flockCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, flockUsage)
		return 2
	}
	action := args[0]
	switch action {
	case "register", "update", "delete", "status":
	default:
		fmt.Fprintf(os.Stderr, "nest flock: unknown command %q\n%s\n", action, flockUsage)
		return 2
	}

	fs := flag.NewFlagSet("nest flock "+action, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	flockURL := fs.String("url", "", "flock public URL")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest flock %s: unexpected arguments: %v\n", action, fs.Args())
		return 2
	}
	if *flockURL == "" {
		fmt.Fprintf(os.Stderr, "nest flock %s: --url is required\n", action)
		return 2
	}

	cfg, err := config.Load(os.Getenv("HUGINN_CONFIG"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: %v\n", err)
		return 1
	}
	level, err := config.ParseLogLevel(cfg.LogLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: %v\n", err)
		return 1
	}
	logger := logging.New(level, cfg.LogFormat)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := store.Open(ctx, store.Options{
		Path:        cfg.DatabasePath(),
		MaxConns:    cfg.DBMaxConns,
		BusyTimeout: cfg.DBBusyTimeout.Std(),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest flock: open database: %v\n", err)
		return 1
	}
	defer func() {
		_ = st.Close()
	}()
	if _, err := st.Migrate(ctx, migrations.FS, logger); err != nil {
		fmt.Fprintf(os.Stderr, "nest flock: migrate: %v\n", err)
		return 1
	}
	nest, err := st.EnsureNest(ctx, cfg.Name, cfg.Description)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest flock: load nest: %v\n", err)
		return 1
	}
	keypair, err := nestkey.LoadOrCreate(cfg.NestKeyPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest flock: load nest key: %v\n", err)
		return 1
	}
	service, err := flock.New(flock.Config{
		NestID:    nest.ID,
		PublicURL: cfg.PublicURL,
		Signer:    keypair,
		AllowHTTP: cfg.Env == "development",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest flock: %v\n", err)
		return 1
	}

	var result flock.Result
	switch action {
	case "register":
		result, err = service.Register(ctx, *flockURL)
	case "update":
		result, err = service.Update(ctx, *flockURL)
	case "delete":
		result, err = service.Delete(ctx, *flockURL)
	case "status":
		result, err = service.Status(ctx, *flockURL)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest flock %s: %v\n", action, err)
		return 1
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintf(os.Stderr, "nest flock %s: write result: %v\n", action, err)
		return 1
	}
	return 0
}
