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
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/huginn/huginn-nest/internal/domain"
)

const memberUsage = `usage:
  nest member roles <user_id>
  nest member role add <user_id> <role_id>
  nest member role remove <user_id> <role_id>`

func memberCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, memberUsage)
		return 2
	}
	switch args[0] {
	case "roles":
		return memberRoles(args[1:])
	case "role":
		return memberRole(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "nest member: unknown command %q\n%s\n", args[0], memberUsage)
		return 2
	}
}

func memberRoles(args []string) int {
	fs := flag.NewFlagSet("nest member roles", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "nest member roles: exactly one user ID is required")
		return 2
	}
	userID := fs.Arg(0)

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	ctx := context.Background()
	if _, err := st.GetMember(ctx, userID); err != nil {
		fmt.Fprintf(os.Stderr, "nest member roles: %v\n", err)
		return 1
	}
	roles, err := st.ListMemberRoles(ctx, userID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest member roles: %v\n", err)
		return 1
	}
	if len(roles) == 0 {
		fmt.Println("no roles")
		return 0
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tPOSITION\tPERMISSIONS")
	for _, role := range roles {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\n",
			role.ID,
			role.Name,
			role.Position,
			strconv.FormatUint(role.Permissions, 10),
		)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "nest member roles: %v\n", err)
		return 1
	}
	return 0
}

func memberRole(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, memberUsage)
		return 2
	}
	switch args[0] {
	case "add":
		return memberRoleChange(args[1:], true)
	case "remove":
		return memberRoleChange(args[1:], false)
	default:
		fmt.Fprintf(os.Stderr, "nest member role: unknown command %q\n%s\n", args[0], memberUsage)
		return 2
	}
}

func memberRoleChange(args []string, add bool) int {
	action := "add"
	if !add {
		action = "remove"
	}
	fs := flag.NewFlagSet("nest member role "+action, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintf(os.Stderr, "nest member role %s: a user ID and a role ID are required\n", action)
		return 2
	}
	userID := fs.Arg(0)
	roleID := fs.Arg(1)

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	roles := domain.NewRoles(st, nil, nil)
	ctx := context.Background()
	var err error
	if add {
		err = roles.Assign(ctx, userID, roleID)
	} else {
		err = roles.Unassign(ctx, userID, roleID)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest member role %s: %v\n", action, err)
		return 1
	}
	if add {
		fmt.Printf("assigned %s to %s\n", roleID, userID)
	} else {
		fmt.Printf("removed %s from %s\n", roleID, userID)
	}
	return 0
}
