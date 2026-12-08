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

package store

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
)

func createTestRole(t *testing.T, st *Store, name string, position int, permissions uint64) Role {
	t.Helper()
	roleID, err := id.New("role")
	if err != nil {
		t.Fatalf("role id: %v", err)
	}
	role, err := st.CreateRole(context.Background(), Role{
		ID:          roleID,
		Name:        name,
		Permissions: permissions,
		Position:    position,
		CreatedAt:   authTestNow,
	})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	return role
}

func TestDefaultRoleSeeded(t *testing.T) {
	st := openMigratedStore(t)
	role, err := st.GetRole(context.Background(), DefaultRoleID)
	if err != nil {
		t.Fatalf("GetRole default: %v", err)
	}
	if role.Name != "@everyone" || !role.IsDefault || role.Position != 0 {
		t.Fatalf("default role = %+v", role)
	}
	if role.Permissions != DefaultRolePermissions {
		t.Fatalf("default permissions = %d, want %d", role.Permissions, DefaultRolePermissions)
	}
	if role.Color != nil || role.Hoist || role.Mentionable {
		t.Fatalf("default role flags = %+v", role)
	}
}

func TestRoleCRUDAndOrdering(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	low := createTestRole(t, st, "Low", 10, 1)
	high := createTestRole(t, st, "High", 20, 2)

	roles, total, err := st.ListRoles(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	if total != 3 || len(roles) != 3 {
		t.Fatalf("roles = %d/%d, want 3/3", len(roles), total)
	}
	if roles[0].ID != high.ID || roles[1].ID != low.ID || roles[2].ID != DefaultRoleID {
		t.Fatalf("role order = %s, %s, %s", roles[0].ID, roles[1].ID, roles[2].ID)
	}

	all, err := st.ListAllRoles(ctx)
	if err != nil {
		t.Fatalf("ListAllRoles: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("all roles = %d, want 3", len(all))
	}

	name := "Renamed"
	color := "#aabbcc"
	permissions := uint64(17)
	position := 30
	hoist := true
	mentionable := true
	updated, err := st.UpdateRole(ctx, low.ID, RolePatch{
		Name:        &name,
		ColorSet:    true,
		Color:       &color,
		Permissions: &permissions,
		Position:    &position,
		Hoist:       &hoist,
		Mentionable: &mentionable,
	}, authTestNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("UpdateRole: %v", err)
	}
	if updated.Name != name || updated.Color == nil || *updated.Color != color ||
		updated.Permissions != permissions || updated.Position != position ||
		!updated.Hoist || !updated.Mentionable {
		t.Fatalf("updated role = %+v", updated)
	}

	cleared, err := st.UpdateRole(ctx, low.ID, RolePatch{ColorSet: true, Color: nil}, authTestNow.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("clear color: %v", err)
	}
	if cleared.Color != nil {
		t.Fatalf("cleared color = %v", cleared.Color)
	}

	if err := st.DeleteRole(ctx, high.ID); err != nil {
		t.Fatalf("DeleteRole: %v", err)
	}
	if _, err := st.GetRole(ctx, high.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRole deleted = %v, want ErrNotFound", err)
	}
	if err := st.DeleteRole(ctx, DefaultRoleID); !errors.Is(err, ErrDefaultRole) {
		t.Fatalf("DeleteRole default = %v, want ErrDefaultRole", err)
	}
}

func TestRolePermissionsPreserveUint64(t *testing.T) {
	st := openMigratedStore(t)
	role := createTestRole(t, st, "AllBits", 1, math.MaxUint64)
	loaded, err := st.GetRole(context.Background(), role.ID)
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if loaded.Permissions != math.MaxUint64 {
		t.Fatalf("permissions = %d, want %d", loaded.Permissions, uint64(math.MaxUint64))
	}
}

func TestMemberRoleAssignmentAndCascade(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("role-member"), "rolemember", authTestNow)
	role := createTestRole(t, st, "Moderator", 10, 16)

	if err := st.AddMemberRole(ctx, user.ID, DefaultRoleID); !errors.Is(err, ErrDefaultRole) {
		t.Fatalf("assign default = %v, want ErrDefaultRole", err)
	}
	if err := st.AddMemberRole(ctx, user.ID, role.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	// Re-adding is idempotent.
	if err := st.AddMemberRole(ctx, user.ID, role.ID); err != nil {
		t.Fatalf("second AddMemberRole: %v", err)
	}

	ids, err := st.MemberRoleIDs(ctx, user.ID)
	if err != nil {
		t.Fatalf("MemberRoleIDs: %v", err)
	}
	if len(ids) != 1 || ids[0] != role.ID {
		t.Fatalf("member role ids = %v", ids)
	}

	member, err := st.GetMember(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetMember: %v", err)
	}
	if len(member.Roles) != 1 || member.Roles[0] != role.ID {
		t.Fatalf("member roles = %v", member.Roles)
	}

	members, _, err := st.ListMembers(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(members) != 1 || len(members[0].Roles) != 1 || members[0].Roles[0] != role.ID {
		t.Fatalf("listed member roles = %v", members)
	}

	if err := st.DeleteRole(ctx, role.ID); err != nil {
		t.Fatalf("DeleteRole: %v", err)
	}
	ids, err = st.MemberRoleIDs(ctx, user.ID)
	if err != nil {
		t.Fatalf("MemberRoleIDs after delete: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("member roles after delete = %v", ids)
	}
}

func TestChannelOverwrites(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("overwrite-member"), "overwritemember", authTestNow)
	role := createTestRole(t, st, "Overwrite", 5, 3)

	roomID, _ := id.New("rm")
	room, err := st.CreateRoom(ctx, Room{ID: roomID, Name: "Room", CreatedAt: authTestNow})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	channelID, _ := id.New("chn")
	channel, err := st.CreateChannel(ctx, Channel{
		ID:        channelID,
		RoomID:    room.ID,
		Type:      "text",
		Name:      "hidden",
		CreatedAt: authTestNow,
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	if err := st.SetChannelRoleOverwrite(ctx, channel.ID, role.ID, 2, 1); err != nil {
		t.Fatalf("SetChannelRoleOverwrite: %v", err)
	}
	if err := st.SetChannelMemberOverwrite(ctx, channel.ID, user.ID, 4, 2); err != nil {
		t.Fatalf("SetChannelMemberOverwrite: %v", err)
	}

	roleOverwrites, err := st.ListChannelRoleOverwrites(ctx, channel.ID)
	if err != nil {
		t.Fatalf("ListChannelRoleOverwrites: %v", err)
	}
	if len(roleOverwrites) != 1 || roleOverwrites[0].RoleID != role.ID ||
		roleOverwrites[0].Allow != 2 || roleOverwrites[0].Deny != 1 {
		t.Fatalf("role overwrites = %+v", roleOverwrites)
	}
	memberOverwrites, err := st.ListChannelMemberOverwrites(ctx, channel.ID)
	if err != nil {
		t.Fatalf("ListChannelMemberOverwrites: %v", err)
	}
	if len(memberOverwrites) != 1 || memberOverwrites[0].UserID != user.ID ||
		memberOverwrites[0].Allow != 4 || memberOverwrites[0].Deny != 2 {
		t.Fatalf("member overwrites = %+v", memberOverwrites)
	}

	if err := st.DeleteChannelRoleOverwrite(ctx, channel.ID, role.ID); err != nil {
		t.Fatalf("DeleteChannelRoleOverwrite: %v", err)
	}
	if err := st.DeleteChannelMemberOverwrite(ctx, channel.ID, user.ID); err != nil {
		t.Fatalf("DeleteChannelMemberOverwrite: %v", err)
	}
	roleOverwrites, _ = st.ListChannelRoleOverwrites(ctx, channel.ID)
	memberOverwrites, _ = st.ListChannelMemberOverwrites(ctx, channel.ID)
	if len(roleOverwrites) != 0 || len(memberOverwrites) != 0 {
		t.Fatalf("overwrites after delete = %v / %v", roleOverwrites, memberOverwrites)
	}
}

func TestAuditInsertAndList(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("audit-actor"), "auditactor", authTestNow)
	role := createTestRole(t, st, "Audited", 5, 1)

	auditID, _ := id.New("aud")
	metadata, _ := json.Marshal(map[string]any{"role_id": role.ID})
	if err := st.InsertAudit(ctx, AuditEntry{
		ID:         auditID,
		ActorID:    &user.ID,
		Action:     "role.update",
		TargetType: "role",
		TargetID:   role.ID,
		Metadata:   metadata,
		CreatedAt:  authTestNow,
	}); err != nil {
		t.Fatalf("InsertAudit: %v", err)
	}

	entries, err := st.ListAudit(ctx, 10)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("audit entries = %d, want 1", len(entries))
	}
	entry := entries[0]
	if entry.Action != "role.update" || entry.TargetID != role.ID ||
		entry.ActorID == nil || *entry.ActorID != user.ID {
		t.Fatalf("audit entry = %+v", entry)
	}
	var decoded map[string]any
	if err := json.Unmarshal(entry.Metadata, &decoded); err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if decoded["role_id"] != role.ID {
		t.Fatalf("metadata = %#v", decoded)
	}
}
