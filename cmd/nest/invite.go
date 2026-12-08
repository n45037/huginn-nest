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
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/huginn/huginn-nest/internal/config"
	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/invite"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

const inviteUsage = `usage:
  nest invite create [--expires 168h] [--max-uses 1]
  nest invite list [--limit 50]
  nest invite revoke <invite_id>`

func inviteCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, inviteUsage)
		return 2
	}
	switch args[0] {
	case "create":
		return inviteCreate(args[1:])
	case "list":
		return inviteList(args[1:])
	case "revoke":
		return inviteRevoke(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "nest invite: unknown command %q\n%s\n", args[0], inviteUsage)
		return 2
	}
}

func inviteCreate(args []string) int {
	fs := flag.NewFlagSet("nest invite create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	expires := fs.Duration("expires", 7*24*time.Hour, "invite lifetime; 0 means never expires")
	maxUses := fs.Int("max-uses", 1, "maximum redemptions; 0 means unlimited")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest invite create: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *expires < 0 {
		fmt.Fprintln(os.Stderr, "nest invite create: --expires must not be negative")
		return 2
	}
	if *maxUses < 0 {
		fmt.Fprintln(os.Stderr, "nest invite create: --max-uses must not be negative")
		return 2
	}

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	inviteCode, err := invite.Generate()
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest invite create: %v\n", err)
		return 1
	}
	inviteID, err := id.New("inv")
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest invite create: %v\n", err)
		return 1
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	record := store.Invite{
		ID:        inviteID,
		CreatedAt: now,
		MaxUses:   *maxUses,
	}
	if *expires > 0 {
		value := now.Add(*expires).UTC().Truncate(time.Millisecond)
		record.ExpiresAt = &value
	}

	if err := st.CreateInvite(context.Background(), record, invite.Hash(inviteCode)); err != nil {
		fmt.Fprintf(os.Stderr, "nest invite create: %v\n", err)
		return 1
	}

	fmt.Printf("id %s\n", record.ID)
	fmt.Printf("code %s\n", inviteCode)
	fmt.Printf("created_at %s\n", protocol.FormatTimestamp(record.CreatedAt))
	if record.ExpiresAt != nil {
		fmt.Printf("expires_at %s\n", protocol.FormatTimestamp(*record.ExpiresAt))
	} else {
		fmt.Println("expires_at never")
	}
	if record.MaxUses == 0 {
		fmt.Println("max_uses unlimited")
	} else {
		fmt.Printf("max_uses %d\n", record.MaxUses)
	}
	fmt.Fprintln(os.Stderr, "nest invite create: store the code now; it cannot be retrieved later")
	return 0
}

func inviteList(args []string) int {
	fs := flag.NewFlagSet("nest invite list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	limit := fs.Int("limit", 50, "maximum invites to print, 1-100")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest invite list: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *limit < 1 || *limit > 100 {
		fmt.Fprintln(os.Stderr, "nest invite list: --limit must be between 1 and 100")
		return 2
	}

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	invites, err := st.ListInvites(context.Background(), *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest invite list: %v\n", err)
		return 1
	}

	now := time.Now().UTC()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tCREATED\tEXPIRES\tUSES\tMAX_USES\tSTATUS")
	for _, record := range invites {
		expiresAt := "never"
		if record.ExpiresAt != nil {
			expiresAt = protocol.FormatTimestamp(*record.ExpiresAt)
		}
		maxUses := "unlimited"
		if record.MaxUses > 0 {
			maxUses = strconv.Itoa(record.MaxUses)
		}
		status := "active"
		switch {
		case record.RevokedAt != nil:
			status = "revoked"
		case !record.Active(now):
			status = "exhausted"
			if record.ExpiresAt != nil && !record.ExpiresAt.After(now) {
				status = "expired"
			}
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n",
			record.ID,
			protocol.FormatTimestamp(record.CreatedAt),
			expiresAt,
			record.Uses,
			maxUses,
			status,
		)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "nest invite list: %v\n", err)
		return 1
	}
	return 0
}

func inviteRevoke(args []string) int {
	fs := flag.NewFlagSet("nest invite revoke", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "nest invite revoke: exactly one invite ID is required")
		return 2
	}
	inviteID := fs.Arg(0)

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	record, err := st.RevokeInvite(context.Background(), inviteID, time.Now().UTC().Truncate(time.Millisecond))
	if errors.Is(err, store.ErrNotFound) {
		fmt.Fprintf(os.Stderr, "nest invite revoke: invite %s not found\n", inviteID)
		return 1
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest invite revoke: %v\n", err)
		return 1
	}
	fmt.Printf("revoked %s\n", record.ID)
	return 0
}

func loadCLIConfig() (config.Config, int) {
	cfg, err := config.Load(os.Getenv("HUGINN_CONFIG"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: %v\n", err)
		return config.Config{}, 1
	}
	return cfg, 0
}

func openCLIStore(cfg config.Config) (*store.Store, int) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{
		Path:        cfg.DatabasePath(),
		MaxConns:    cfg.DBMaxConns,
		BusyTimeout: cfg.DBBusyTimeout.Std(),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: database unavailable: %v\n", err)
		return nil, 1
	}
	if _, err := st.Migrate(ctx, migrations.FS, nil); err != nil {
		_ = st.Close()
		fmt.Fprintf(os.Stderr, "nest: migration failed: %v\n", err)
		return nil, 1
	}
	return st, 0
}

func closeCLIStore(st *store.Store) {
	if err := st.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "nest: close database: %v\n", err)
	}
}
