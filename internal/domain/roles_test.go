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

package domain

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

func newTestRoles(t *testing.T) (*Roles, *store.Store) {
	t.Helper()
	_, st := newTestCommunity(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewRoles(st, func() time.Time { return domainTestNow }, logger), st
}

func ownerActor(userID string) RoleActor {
	return RoleActor{
		UserID:          userID,
		CanManageRoles:  true,
		IsOwner:         true,
		IsAdministrator: true,
		HighestPosition: 1 << 30,
	}
}

func TestRoleCreateUpdateDelete(t *testing.T) {
	roles, st := newTestRoles(t)
	ctx := context.Background()
	owner := seedDomainMember(t, st, "roleowner", domainTestNow)
	actor := ownerActor(owner.ID)

	position := 10
	permissions := uint64(17)
	color := "#AABBCC"
	hoist := true
	created, err := roles.Create(ctx, actor, CreateRoleInput{
		Name:        "  Moderator  ",
		Position:    &position,
		Permissions: &permissions,
		Color:       &color,
		Hoist:       &hoist,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Name != "Moderator" || created.Position != 10 || created.Permissions != 17 {
		t.Fatalf("created = %+v", created)
	}
	if created.Color == nil || *created.Color != "#aabbcc" || !created.Hoist {
		t.Fatalf("created flags = %+v", created)
	}

	list, total, err := roles.List(ctx, 0, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(list) != 2 || list[0].ID != created.ID {
		t.Fatalf("list = %+v, total = %d", list, total)
	}

	name := "Renamed"
	mentionable := true
	updated, err := roles.Update(ctx, actor, created.ID, UpdateRoleInput{
		Name:        &name,
		Mentionable: &mentionable,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != name || !updated.Mentionable {
		t.Fatalf("updated = %+v", updated)
	}

	if err := roles.Delete(ctx, actor, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := roles.Get(ctx, created.ID); err == nil {
		t.Fatal("Get returned a deleted role")
	}

	entries, err := st.ListAudit(ctx, 10)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("audit entries = %d, want 3", len(entries))
	}
	for _, entry := range entries {
		if entry.TargetType != "role" || entry.ActorID == nil {
			t.Fatalf("audit entry = %+v", entry)
		}
	}
}

func TestRoleDefaultProtections(t *testing.T) {
	roles, st := newTestRoles(t)
	ctx := context.Background()
	owner := seedDomainMember(t, st, "defaultowner", domainTestNow)
	actor := ownerActor(owner.ID)

	permissions := uint64(3)
	updated, err := roles.Update(ctx, actor, store.DefaultRoleID, UpdateRoleInput{
		Permissions: &permissions,
	})
	if err != nil {
		t.Fatalf("update default permissions: %v", err)
	}
	if updated.Permissions != permissions {
		t.Fatalf("default permissions = %d", updated.Permissions)
	}

	name := "everyone"
	if _, err := roles.Update(ctx, actor, store.DefaultRoleID, UpdateRoleInput{Name: &name}); err == nil {
		t.Fatal("renamed the default role")
	} else {
		wantDomainCode(t, err, "conflict")
	}
	position := 5
	if _, err := roles.Update(ctx, actor, store.DefaultRoleID, UpdateRoleInput{Position: &position}); err == nil {
		t.Fatal("moved the default role")
	} else {
		wantDomainCode(t, err, "conflict")
	}
	if err := roles.Delete(ctx, actor, store.DefaultRoleID); err == nil {
		t.Fatal("deleted the default role")
	} else {
		wantDomainCode(t, err, "conflict")
	}
}

func TestRoleValidation(t *testing.T) {
	roles, _ := newTestRoles(t)
	ctx := context.Background()
	actor := ownerActor("usr_01ARZ3NDEKTSV4RRFFQ69G5FAV")

	tests := []struct {
		name  string
		input CreateRoleInput
	}{
		{name: "empty name", input: CreateRoleInput{Name: "  "}},
		{name: "long name", input: CreateRoleInput{Name: strings.Repeat("x", 101)}},
		{name: "bad color", input: CreateRoleInput{Name: "Bad", Color: stringPtr("red")}},
		{name: "bad position", input: CreateRoleInput{Name: "Bad", Position: intPtr(-1)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := roles.Create(ctx, actor, test.input); err == nil {
				t.Fatal("Create accepted invalid input")
			} else {
				wantDomainCode(t, err, "invalid_request")
			}
		})
	}

	if _, err := roles.Get(ctx, "bogus"); err == nil {
		t.Fatal("Get accepted a malformed role ID")
	} else {
		wantDomainCode(t, err, "invalid_request")
	}
	if _, err := roles.Update(ctx, actor, store.DefaultRoleID, UpdateRoleInput{}); err == nil {
		t.Fatal("Update accepted an empty patch")
	} else {
		wantDomainCode(t, err, "invalid_request")
	}
	if _, err := roles.Update(ctx, actor, "bogus", UpdateRoleInput{Hoist: boolPtr(true)}); err == nil {
		t.Fatal("Update accepted a malformed role ID")
	} else {
		wantDomainCode(t, err, "invalid_request")
	}

	noManage := actor
	noManage.CanManageRoles = false
	if _, err := roles.Create(ctx, noManage, CreateRoleInput{Name: "Nope"}); err == nil {
		t.Fatal("Create accepted an actor without MANAGE_ROLES")
	} else {
		wantDomainCode(t, err, "forbidden")
	}
}

func TestRoleHierarchy(t *testing.T) {
	roles, st := newTestRoles(t)
	ctx := context.Background()
	owner := seedDomainMember(t, st, "hierarchyowner", domainTestNow)
	ownerRole := ownerActor(owner.ID)

	high := 10
	top, err := roles.Create(ctx, ownerRole, CreateRoleInput{Name: "Top", Position: &high})
	if err != nil {
		t.Fatalf("create top: %v", err)
	}
	nine := 9
	low, err := roles.Create(ctx, ownerRole, CreateRoleInput{Name: "Low", Position: &nine})
	if err != nil {
		t.Fatalf("create low: %v", err)
	}

	actor := RoleActor{
		UserID:          owner.ID,
		CanManageRoles:  true,
		HighestPosition: 10,
	}
	if _, err := roles.Create(ctx, actor, CreateRoleInput{Name: "AtTop", Position: &high}); err == nil {
		t.Fatal("created a role at the actor's highest position")
	} else {
		wantDomainCode(t, err, "forbidden")
	}
	eight := 8
	if _, err := roles.Create(ctx, actor, CreateRoleInput{Name: "Under", Position: &eight}); err != nil {
		t.Fatalf("create under highest: %v", err)
	}
	if _, err := roles.Update(ctx, actor, top.ID, UpdateRoleInput{Hoist: boolPtr(true)}); err == nil {
		t.Fatal("updated a role at the actor's highest position")
	} else {
		wantDomainCode(t, err, "forbidden")
	}
	if _, err := roles.Update(ctx, actor, low.ID, UpdateRoleInput{Hoist: boolPtr(true)}); err != nil {
		t.Fatalf("update below highest: %v", err)
	}
	if _, err := roles.Update(ctx, actor, low.ID, UpdateRoleInput{Position: &high}); err == nil {
		t.Fatal("moved a role to the actor's highest position")
	} else {
		wantDomainCode(t, err, "forbidden")
	}
	if err := roles.Delete(ctx, actor, top.ID); err == nil {
		t.Fatal("deleted a role at the actor's highest position")
	} else {
		wantDomainCode(t, err, "forbidden")
	}
	if err := roles.Delete(ctx, actor, low.ID); err != nil {
		t.Fatalf("delete below highest: %v", err)
	}

	admin := actor
	admin.IsAdministrator = true
	if _, err := roles.Update(ctx, admin, top.ID, UpdateRoleInput{Hoist: boolPtr(true)}); err != nil {
		t.Fatalf("administrator update: %v", err)
	}
}

func TestRoleAssignAndUnassign(t *testing.T) {
	roles, st := newTestRoles(t)
	ctx := context.Background()
	owner := seedDomainMember(t, st, "assignowner", domainTestNow)
	user := seedDomainMember(t, st, "assigned", domainTestNow)
	role, err := roles.Create(ctx, ownerActor(owner.ID), CreateRoleInput{Name: "Assigned"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := roles.Assign(ctx, user.ID, role.ID); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	ids, err := st.MemberRoleIDs(ctx, user.ID)
	if err != nil {
		t.Fatalf("MemberRoleIDs: %v", err)
	}
	if len(ids) != 1 || ids[0] != role.ID {
		t.Fatalf("assigned roles = %v", ids)
	}
	if err := roles.Assign(ctx, user.ID, store.DefaultRoleID); err == nil {
		t.Fatal("assigned the default role")
	} else {
		wantDomainCode(t, err, "conflict")
	}
	if err := roles.Unassign(ctx, user.ID, role.ID); err != nil {
		t.Fatalf("Unassign: %v", err)
	}
	ids, _ = st.MemberRoleIDs(ctx, user.ID)
	if len(ids) != 0 {
		t.Fatalf("roles after unassign = %v", ids)
	}

	entries, err := st.ListAudit(ctx, 10)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	actions := map[string]int{}
	for _, entry := range entries {
		actions[entry.Action]++
	}
	if actions["role.create"] != 1 || actions["role.assigned"] != 1 || actions["role.unassigned"] != 1 {
		t.Fatalf("audit actions = %#v", actions)
	}
}
