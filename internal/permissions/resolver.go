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
	"sync"

	"github.com/huginn/huginn-nest/internal/store"
)

// ErrNoDefaultRole means the @everyone row is missing; the nest is corrupt.
var ErrNoDefaultRole = errors.New("permissions: default role is missing")

// Loader is the persistence surface for permission resolution.
type Loader interface {
	ListAllRoles(ctx context.Context) ([]store.Role, error)
	MemberRoleIDs(ctx context.Context, userID string) ([]string, error)
	ListChannelRoleOverwrites(ctx context.Context, channelID string) ([]store.RoleOverwrite, error)
	ListChannelMemberOverwrites(ctx context.Context, channelID string) ([]store.MemberOverwrite, error)
	ListAllChannels(ctx context.Context, roomID string) ([]store.Channel, error)
}

// Authority is a member's role-hierarchy position. The owner and administrators
// bypass hierarchy checks.
type Authority struct {
	IsOwner         bool
	IsAdministrator bool
	HighestPosition int
}

// Resolver computes effective permission sets from the default role, assigned
// roles, ADMINISTRATOR, and channel overwrites. The global role list is cached
// until Invalidate; member assignments are read per request so operator CLI
// changes apply immediately.
type Resolver struct {
	loader Loader

	mu    sync.RWMutex
	roles []store.Role
}

// NewResolver builds a resolver over loader.
func NewResolver(loader Loader) *Resolver {
	return &Resolver{loader: loader}
}

// Invalidate drops the cached role list.
func (r *Resolver) Invalidate() {
	r.mu.Lock()
	r.roles = nil
	r.mu.Unlock()
}

// Resolve returns the effective permissions for a user in a channel. An empty
// channelID resolves nest-wide permissions without overwrites.
func (r *Resolver) Resolve(ctx context.Context, userID string, isOwner bool, channelID string) (Set, error) {
	if isOwner {
		return All, nil
	}
	roles, err := r.rolesSnapshot(ctx)
	if err != nil {
		return 0, err
	}
	defaultRole, err := findDefaultRole(roles)
	if err != nil {
		return 0, err
	}

	roleIDs, err := r.loader.MemberRoleIDs(ctx, userID)
	if err != nil {
		return 0, err
	}
	assigned, base := r.basePermissions(roles, defaultRole, roleIDs)
	if base.Has(Administrator) {
		return All, nil
	}
	if channelID == "" {
		return base, nil
	}

	roleOverwrites, err := r.loader.ListChannelRoleOverwrites(ctx, channelID)
	if err != nil {
		return 0, err
	}
	var roleAllow, roleDeny Set
	for _, overwrite := range roleOverwrites {
		if overwrite.RoleID == defaultRole.ID || assigned[overwrite.RoleID] {
			roleAllow |= Set(overwrite.Allow)
			roleDeny |= Set(overwrite.Deny)
		}
	}
	base = (base | roleAllow) &^ roleDeny

	memberOverwrites, err := r.loader.ListChannelMemberOverwrites(ctx, channelID)
	if err != nil {
		return 0, err
	}
	for _, overwrite := range memberOverwrites {
		if overwrite.UserID == userID {
			base = (base | Set(overwrite.Allow)) &^ Set(overwrite.Deny)
			break
		}
	}
	return base, nil
}

// Has reports whether the user holds every bit in want.
func (r *Resolver) Has(ctx context.Context, userID string, isOwner bool, channelID string, want Set) (bool, error) {
	resolved, err := r.Resolve(ctx, userID, isOwner, channelID)
	if err != nil {
		return false, err
	}
	return resolved.Has(want), nil
}

// Authority returns the user's hierarchy position and administrator state.
func (r *Resolver) Authority(ctx context.Context, userID string, isOwner bool) (Authority, error) {
	if isOwner {
		return Authority{IsOwner: true, IsAdministrator: true, HighestPosition: math.MaxInt}, nil
	}
	roles, err := r.rolesSnapshot(ctx)
	if err != nil {
		return Authority{}, err
	}
	defaultRole, err := findDefaultRole(roles)
	if err != nil {
		return Authority{}, err
	}
	roleIDs, err := r.loader.MemberRoleIDs(ctx, userID)
	if err != nil {
		return Authority{}, err
	}

	authority := Authority{HighestPosition: defaultRole.Position}
	if Set(defaultRole.Permissions).Has(Administrator) {
		authority.IsAdministrator = true
	}
	byID := rolesByID(roles)
	for _, roleID := range roleIDs {
		role, ok := byID[roleID]
		if !ok {
			continue
		}
		if role.Position > authority.HighestPosition {
			authority.HighestPosition = role.Position
		}
		if Set(role.Permissions).Has(Administrator) {
			authority.IsAdministrator = true
		}
	}
	return authority, nil
}

// CanViewChannel reports whether the user holds VIEW_CHANNEL in the channel.
func (r *Resolver) CanViewChannel(ctx context.Context, userID string, isOwner bool, channelID string) (bool, error) {
	return r.Has(ctx, userID, isOwner, channelID, ViewChannel)
}

// ViewableChannels returns the channel IDs the user can view. The gateway uses
// this snapshot to filter replay.
func (r *Resolver) ViewableChannels(ctx context.Context, userID string, isOwner bool) (map[string]struct{}, error) {
	channels, err := r.loader.ListAllChannels(ctx, "")
	if err != nil {
		return nil, err
	}
	viewable := make(map[string]struct{}, len(channels))
	if isOwner {
		for _, channel := range channels {
			viewable[channel.ID] = struct{}{}
		}
		return viewable, nil
	}
	for _, channel := range channels {
		allowed, err := r.CanViewChannel(ctx, userID, false, channel.ID)
		if err != nil {
			return nil, err
		}
		if allowed {
			viewable[channel.ID] = struct{}{}
		}
	}
	return viewable, nil
}

func (r *Resolver) rolesSnapshot(ctx context.Context) ([]store.Role, error) {
	r.mu.RLock()
	roles := r.roles
	r.mu.RUnlock()
	if roles != nil {
		return roles, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.roles != nil {
		return r.roles, nil
	}
	loaded, err := r.loader.ListAllRoles(ctx)
	if err != nil {
		return nil, err
	}
	r.roles = loaded
	return loaded, nil
}

func (r *Resolver) basePermissions(roles []store.Role, defaultRole store.Role, roleIDs []string) (map[string]bool, Set) {
	assigned := make(map[string]bool, len(roleIDs))
	base := Set(defaultRole.Permissions)
	byID := rolesByID(roles)
	for _, roleID := range roleIDs {
		role, ok := byID[roleID]
		if !ok || role.IsDefault {
			continue
		}
		assigned[roleID] = true
		base |= Set(role.Permissions)
	}
	return assigned, base
}

func findDefaultRole(roles []store.Role) (store.Role, error) {
	for _, role := range roles {
		if role.IsDefault {
			return role, nil
		}
	}
	return store.Role{}, ErrNoDefaultRole
}

func rolesByID(roles []store.Role) map[string]store.Role {
	byID := make(map[string]store.Role, len(roles))
	for _, role := range roles {
		byID[role.ID] = role
	}
	return byID
}
