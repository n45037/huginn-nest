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

package permissions

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/huginn/huginn-nest/internal/store"
)

type fakeLoader struct {
	roles            []store.Role
	memberRoles      map[string][]string
	roleOverwrites   map[string][]store.RoleOverwrite
	memberOverwrites map[string][]store.MemberOverwrite
	channels         []store.Channel
	roleCalls        int
	memberRoleCalls  int
}

func (f *fakeLoader) ListAllRoles(context.Context) ([]store.Role, error) {
	f.roleCalls++
	return f.roles, nil
}

func (f *fakeLoader) MemberRoleIDs(_ context.Context, userID string) ([]string, error) {
	f.memberRoleCalls++
	return f.memberRoles[userID], nil
}

func (f *fakeLoader) ListChannelRoleOverwrites(_ context.Context, channelID string) ([]store.RoleOverwrite, error) {
	return f.roleOverwrites[channelID], nil
}

func (f *fakeLoader) ListChannelMemberOverwrites(_ context.Context, channelID string) ([]store.MemberOverwrite, error) {
	return f.memberOverwrites[channelID], nil
}

func (f *fakeLoader) ListAllChannels(context.Context, string) ([]store.Channel, error) {
	return f.channels, nil
}

func testRole(id string, position int, permissions uint64) store.Role {
	return store.Role{ID: id, Name: id, Position: position, Permissions: permissions}
}

func testDefaultRole(permissions uint64) store.Role {
	return store.Role{
		ID:          store.DefaultRoleID,
		Name:        "@everyone",
		Position:    0,
		Permissions: permissions,
		IsDefault:   true,
	}
}

func newFakeLoader() *fakeLoader {
	return &fakeLoader{
		memberRoles:      make(map[string][]string),
		roleOverwrites:   make(map[string][]store.RoleOverwrite),
		memberOverwrites: make(map[string][]store.MemberOverwrite),
	}
}

func TestResolveBaseAndRoles(t *testing.T) {
	loader := newFakeLoader()
	loader.roles = []store.Role{
		testDefaultRole(uint64(ViewChannel | SendMessages)),
		testRole("role_a", 10, uint64(ManageMessages|SendMessages)),
		testRole("role_b", 20, uint64(MentionEveryone)),
	}
	loader.memberRoles["usr_01ARZ3NDEKTSV4RRFFQ69G5FAV"] = []string{"role_a", "role_b"}
	resolver := NewResolver(loader)
	ctx := context.Background()

	got, err := resolver.Resolve(ctx, "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV", false, "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := ViewChannel | SendMessages | ManageMessages | MentionEveryone
	if got != want {
		t.Fatalf("permissions = %d, want %d", got, want)
	}

	ok, err := resolver.Has(ctx, "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV", false, "", ManageMessages)
	if err != nil || !ok {
		t.Fatalf("Has = %v, %v; want true, nil", ok, err)
	}
	ok, _ = resolver.Has(ctx, "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV", false, "", KickMembers)
	if ok {
		t.Fatal("Has reported an ungranted permission")
	}
}

func TestResolveAdministrator(t *testing.T) {
	loader := newFakeLoader()
	loader.roles = []store.Role{
		testDefaultRole(uint64(ViewChannel)),
		testRole("role_admin", 10, uint64(Administrator|SendMessages)),
	}
	loader.memberRoles["usr_admin"] = []string{"role_admin"}
	loader.roleOverwrites["chn_hidden"] = []store.RoleOverwrite{
		{RoleID: "role_admin", Deny: uint64(ViewChannel | SendMessages)},
	}
	resolver := NewResolver(loader)

	got, err := resolver.Resolve(context.Background(), "usr_admin", false, "chn_hidden")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != All {
		t.Fatalf("administrator permissions = %d, want All", got)
	}
}

func TestResolveOverwrites(t *testing.T) {
	ctx := context.Background()
	loader := newFakeLoader()
	loader.roles = []store.Role{
		testDefaultRole(uint64(ViewChannel | SendMessages)),
		testRole("role_a", 10, 0),
		testRole("role_b", 20, 0),
	}
	userID := "usr_overwritten"
	loader.memberRoles[userID] = []string{"role_a", "role_b"}
	loader.roleOverwrites["chn_one"] = []store.RoleOverwrite{
		{RoleID: "role_a", Allow: uint64(SendMessages), Deny: uint64(ViewChannel)},
	}
	loader.memberOverwrites["chn_one"] = []store.MemberOverwrite{
		{UserID: userID, Allow: uint64(ViewChannel), Deny: uint64(SendMessages)},
	}
	resolver := NewResolver(loader)

	got, err := resolver.Resolve(ctx, userID, false, "chn_one")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !got.Has(ViewChannel) {
		t.Fatal("member overwrite allow did not grant VIEW_CHANNEL")
	}
	if got.Has(SendMessages) {
		t.Fatal("member overwrite deny did not beat the role allow")
	}

	// Deny wins inside the role tier when two assigned roles disagree.
	loader.roleOverwrites["chn_two"] = []store.RoleOverwrite{
		{RoleID: "role_a", Allow: uint64(SendMessages)},
		{RoleID: "role_b", Deny: uint64(SendMessages)},
	}
	got, err = resolver.Resolve(ctx, userID, false, "chn_two")
	if err != nil {
		t.Fatalf("Resolve two: %v", err)
	}
	if got.Has(SendMessages) {
		t.Fatal("role tier deny did not beat role tier allow")
	}

	// The default role's overwrite applies to every member.
	loader.roleOverwrites["chn_three"] = []store.RoleOverwrite{
		{RoleID: store.DefaultRoleID, Deny: uint64(SendMessages)},
	}
	got, err = resolver.Resolve(ctx, userID, false, "chn_three")
	if err != nil {
		t.Fatalf("Resolve three: %v", err)
	}
	if got.Has(SendMessages) || !got.Has(ViewChannel) {
		t.Fatalf("default overwrite = %d, want VIEW_CHANNEL only", got)
	}
}

func TestResolveUnknownRoleAndMissingDefault(t *testing.T) {
	ctx := context.Background()
	loader := newFakeLoader()
	loader.roles = []store.Role{testDefaultRole(uint64(ViewChannel))}
	loader.memberRoles["usr_x"] = []string{"role_missing"}
	resolver := NewResolver(loader)

	got, err := resolver.Resolve(ctx, "usr_x", false, "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != ViewChannel {
		t.Fatalf("permissions = %d, want %d", got, ViewChannel)
	}

	loader.roles = nil
	resolver.Invalidate()
	if _, err := resolver.Resolve(ctx, "usr_x", false, ""); !errors.Is(err, ErrNoDefaultRole) {
		t.Fatalf("missing default = %v, want ErrNoDefaultRole", err)
	}
}

func TestAuthority(t *testing.T) {
	ctx := context.Background()
	loader := newFakeLoader()
	loader.roles = []store.Role{
		testDefaultRole(uint64(ViewChannel)),
		testRole("role_a", 10, uint64(ManageMessages)),
		testRole("role_b", 20, uint64(0)),
	}
	loader.memberRoles["usr_a"] = []string{"role_a", "role_b"}
	loader.memberRoles["usr_admin"] = []string{"role_admin"}
	loader.roles = append(loader.roles, testRole("role_admin", 30, uint64(Administrator)))
	resolver := NewResolver(loader)

	authority, err := resolver.Authority(ctx, "usr_a", false)
	if err != nil {
		t.Fatalf("Authority: %v", err)
	}
	if authority.IsOwner || authority.IsAdministrator || authority.HighestPosition != 20 {
		t.Fatalf("authority = %+v", authority)
	}

	authority, err = resolver.Authority(ctx, "usr_admin", false)
	if err != nil {
		t.Fatalf("Authority admin: %v", err)
	}
	if !authority.IsAdministrator || authority.HighestPosition != 30 {
		t.Fatalf("admin authority = %+v", authority)
	}

	owner, err := resolver.Authority(ctx, "usr_owner", true)
	if err != nil {
		t.Fatalf("Authority owner: %v", err)
	}
	if !owner.IsOwner || !owner.IsAdministrator || owner.HighestPosition != math.MaxInt {
		t.Fatalf("owner authority = %+v", owner)
	}
}

func TestRoleCacheInvalidation(t *testing.T) {
	ctx := context.Background()
	loader := newFakeLoader()
	loader.roles = []store.Role{testDefaultRole(uint64(ViewChannel))}
	resolver := NewResolver(loader)

	if _, err := resolver.Resolve(ctx, "usr_a", false, ""); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if _, err := resolver.Resolve(ctx, "usr_a", false, ""); err != nil {
		t.Fatalf("Resolve second: %v", err)
	}
	if loader.roleCalls != 1 {
		t.Fatalf("role loads = %d, want 1", loader.roleCalls)
	}
	if loader.memberRoleCalls != 2 {
		t.Fatalf("member role loads = %d, want 2", loader.memberRoleCalls)
	}

	resolver.Invalidate()
	if _, err := resolver.Resolve(ctx, "usr_a", false, ""); err != nil {
		t.Fatalf("Resolve after invalidate: %v", err)
	}
	if loader.roleCalls != 2 {
		t.Fatalf("role loads after invalidate = %d, want 2", loader.roleCalls)
	}
}

func TestViewableChannels(t *testing.T) {
	ctx := context.Background()
	loader := newFakeLoader()
	loader.roles = []store.Role{testDefaultRole(uint64(ViewChannel))}
	loader.channels = []store.Channel{
		{ID: "chn_one"},
		{ID: "chn_two"},
	}
	loader.roleOverwrites["chn_two"] = []store.RoleOverwrite{
		{RoleID: store.DefaultRoleID, Deny: uint64(ViewChannel)},
	}
	resolver := NewResolver(loader)

	viewable, err := resolver.ViewableChannels(ctx, "usr_a", false)
	if err != nil {
		t.Fatalf("ViewableChannels: %v", err)
	}
	if _, ok := viewable["chn_one"]; !ok {
		t.Fatal("chn_one is not viewable")
	}
	if _, ok := viewable["chn_two"]; ok {
		t.Fatal("chn_two should be hidden")
	}

	all, err := resolver.ViewableChannels(ctx, "usr_owner", true)
	if err != nil {
		t.Fatalf("ViewableChannels owner: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("owner viewable = %v", all)
	}
}
