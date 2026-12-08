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
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	maxRoleNameLength = 100
	maxRolePosition   = 1000
)

var (
	roleIDPattern    = regexp.MustCompile(`^role_[0-9A-HJKMNP-TV-Z]{26}$`)
	roleColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

// RoleStore is the persistence surface for roles.
type RoleStore interface {
	ListRoles(ctx context.Context, offset, limit int) ([]store.Role, int64, error)
	ListAllRoles(ctx context.Context) ([]store.Role, error)
	GetRole(ctx context.Context, roleID string) (store.Role, error)
	CreateRole(ctx context.Context, role store.Role) (store.Role, error)
	UpdateRole(ctx context.Context, roleID string, patch store.RolePatch, now time.Time) (store.Role, error)
	DeleteRole(ctx context.Context, roleID string) error
	NextRolePosition(ctx context.Context) (int, error)
	AddMemberRole(ctx context.Context, userID, roleID string) error
	RemoveMemberRole(ctx context.Context, userID, roleID string) error
	InsertAudit(ctx context.Context, entry store.AuditEntry) error
}

// RoleActor is the acting member's role authority. The permission layer builds
// it from the effective permissions and highest role position.
type RoleActor struct {
	UserID          string
	CanManageRoles  bool
	IsOwner         bool
	IsAdministrator bool
	HighestPosition int
}

// CreateRoleInput is a validated role create request.
type CreateRoleInput struct {
	Name        string
	Color       *string
	Permissions *uint64
	Position    *int
	Hoist       *bool
	Mentionable *bool
}

// UpdateRoleInput is a partial role update. ColorSet distinguishes an omitted
// color from an explicit null.
type UpdateRoleInput struct {
	Name        *string
	ColorSet    bool
	Color       *string
	Permissions *uint64
	Position    *int
	Hoist       *bool
	Mentionable *bool
}

// Roles implements role CRUD and hierarchy rules.
type Roles struct {
	store  RoleStore
	now    func() time.Time
	logger *slog.Logger
}

// NewRoles builds the role service.
func NewRoles(store RoleStore, now func() time.Time, logger *slog.Logger) *Roles {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Roles{store: store, now: now, logger: logger}
}

// List returns a validated role page ordered by descending position.
func (r *Roles) List(ctx context.Context, offset, limit int) ([]store.Role, int64, error) {
	if offset < 0 {
		return nil, 0, InvalidField("cursor", "must not point before the first item")
	}
	if limit < 1 || limit > 100 {
		return nil, 0, InvalidField("limit", "must be between 1 and 100")
	}
	roles, total, err := r.store.ListRoles(ctx, offset, limit)
	if err != nil {
		return nil, 0, Internal(err)
	}
	return roles, total, nil
}

// Get returns one role.
func (r *Roles) Get(ctx context.Context, roleID string) (store.Role, error) {
	if err := validateRoleID(roleID); err != nil {
		return store.Role{}, err
	}
	role, err := r.store.GetRole(ctx, roleID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Role{}, ErrNotFound
	}
	if err != nil {
		return store.Role{}, Internal(err)
	}
	return role, nil
}

// Create validates hierarchy and creates a role.
func (r *Roles) Create(ctx context.Context, actor RoleActor, input CreateRoleInput) (store.Role, error) {
	if !actor.CanManageRoles {
		return store.Role{}, ErrForbidden
	}
	name, err := normalizeRoleName(input.Name)
	if err != nil {
		return store.Role{}, err
	}
	color, err := normalizeRoleColor(input.Color)
	if err != nil {
		return store.Role{}, err
	}

	position := 0
	if input.Position != nil {
		if err := validateRolePosition(*input.Position); err != nil {
			return store.Role{}, err
		}
		position = *input.Position
	} else {
		position, err = r.store.NextRolePosition(ctx)
		if err != nil {
			return store.Role{}, Internal(err)
		}
	}
	if !actor.IsOwner && !actor.IsAdministrator && position >= actor.HighestPosition {
		return store.Role{}, ErrForbidden
	}

	permissions := uint64(0)
	if input.Permissions != nil {
		permissions = *input.Permissions
	}
	roleID, err := id.New("role")
	if err != nil {
		return store.Role{}, Internal(err)
	}
	role, err := r.store.CreateRole(ctx, store.Role{
		ID:          roleID,
		Name:        name,
		Color:       color,
		Permissions: permissions,
		Position:    position,
		Hoist:       boolValue(input.Hoist),
		Mentionable: boolValue(input.Mentionable),
		IsDefault:   false,
		CreatedAt:   r.now().UTC().Truncate(time.Millisecond),
	})
	if err != nil {
		return store.Role{}, Internal(err)
	}
	r.audit(ctx, actor.UserID, "role.create", role.ID, map[string]any{
		"name":     role.Name,
		"position": role.Position,
	})
	return role, nil
}

// Update validates hierarchy and applies a partial role update.
func (r *Roles) Update(ctx context.Context, actor RoleActor, roleID string, input UpdateRoleInput) (store.Role, error) {
	if !actor.CanManageRoles {
		return store.Role{}, ErrForbidden
	}
	if err := validateRoleID(roleID); err != nil {
		return store.Role{}, err
	}
	role, err := r.store.GetRole(ctx, roleID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Role{}, ErrNotFound
	}
	if err != nil {
		return store.Role{}, Internal(err)
	}
	if input.Name == nil && !input.ColorSet && input.Permissions == nil &&
		input.Position == nil && input.Hoist == nil && input.Mentionable == nil {
		return store.Role{}, InvalidField("request", "at least one field is required")
	}

	patch := store.RolePatch{
		ColorSet: input.ColorSet,
		Hoist:    input.Hoist,
	}
	if input.Name != nil {
		name, err := normalizeRoleName(*input.Name)
		if err != nil {
			return store.Role{}, err
		}
		if role.IsDefault {
			return store.Role{}, Conflict("role", role.ID)
		}
		patch.Name = &name
	}
	if input.ColorSet {
		color, err := normalizeRoleColor(input.Color)
		if err != nil {
			return store.Role{}, err
		}
		patch.Color = color
	}
	if input.Permissions != nil {
		patch.Permissions = input.Permissions
	}
	if input.Position != nil {
		if role.IsDefault {
			return store.Role{}, Conflict("role", role.ID)
		}
		if err := validateRolePosition(*input.Position); err != nil {
			return store.Role{}, err
		}
		patch.Position = input.Position
	}
	if input.Mentionable != nil {
		patch.Mentionable = input.Mentionable
	}

	if !actor.IsOwner && !actor.IsAdministrator {
		if role.Position >= actor.HighestPosition {
			return store.Role{}, ErrForbidden
		}
		if patch.Position != nil && *patch.Position >= actor.HighestPosition {
			return store.Role{}, ErrForbidden
		}
	}

	updated, err := r.store.UpdateRole(ctx, roleID, patch, r.now().UTC().Truncate(time.Millisecond))
	if errors.Is(err, store.ErrNotFound) {
		return store.Role{}, ErrNotFound
	}
	if err != nil {
		return store.Role{}, Internal(err)
	}
	r.audit(ctx, actor.UserID, "role.update", updated.ID, map[string]any{
		"name":     updated.Name,
		"position": updated.Position,
	})
	return updated, nil
}

// Delete validates hierarchy and removes a non-default role.
func (r *Roles) Delete(ctx context.Context, actor RoleActor, roleID string) error {
	if !actor.CanManageRoles {
		return ErrForbidden
	}
	if err := validateRoleID(roleID); err != nil {
		return err
	}
	role, err := r.store.GetRole(ctx, roleID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return Internal(err)
	}
	if role.IsDefault {
		return Conflict("role", role.ID)
	}
	if !actor.IsOwner && !actor.IsAdministrator && role.Position >= actor.HighestPosition {
		return ErrForbidden
	}

	if err := r.store.DeleteRole(ctx, roleID); errors.Is(err, store.ErrDefaultRole) {
		return Conflict("role", roleID)
	} else if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	} else if err != nil {
		return Internal(err)
	}
	r.audit(ctx, actor.UserID, "role.delete", roleID, map[string]any{
		"name":     role.Name,
		"position": role.Position,
	})
	return nil
}

// Assign records a member role assignment without a wire endpoint. It is used
// by the local operator CLI.
func (r *Roles) Assign(ctx context.Context, userID, roleID string) error {
	if !strings.HasPrefix(userID, "usr_") {
		return InvalidField("user_id", "must be a user ID with the usr_ prefix")
	}
	if err := validateRoleID(roleID); err != nil {
		return err
	}
	if err := r.store.AddMemberRole(ctx, userID, roleID); errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	} else if errors.Is(err, store.ErrDefaultRole) {
		return Conflict("role", roleID)
	} else if err != nil {
		return Internal(err)
	}
	r.audit(ctx, "", "role.assigned", roleID, map[string]any{"user_id": userID})
	return nil
}

// Unassign removes a member role assignment without a wire endpoint.
func (r *Roles) Unassign(ctx context.Context, userID, roleID string) error {
	if !strings.HasPrefix(userID, "usr_") {
		return InvalidField("user_id", "must be a user ID with the usr_ prefix")
	}
	if err := validateRoleID(roleID); err != nil {
		return err
	}
	if err := r.store.RemoveMemberRole(ctx, userID, roleID); errors.Is(err, store.ErrDefaultRole) {
		return Conflict("role", roleID)
	} else if err != nil {
		return Internal(err)
	}
	r.audit(ctx, "", "role.unassigned", roleID, map[string]any{"user_id": userID})
	return nil
}

func (r *Roles) audit(ctx context.Context, actorID, action, roleID string, metadata map[string]any) {
	auditID, err := id.New("aud")
	if err != nil {
		r.logger.Warn("audit id generation failed", "action", action, "error", err)
		return
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		r.logger.Warn("audit metadata marshal failed", "action", action, "error", err)
		return
	}
	var actor *string
	if actorID != "" {
		actor = &actorID
	}
	if err := r.store.InsertAudit(ctx, store.AuditEntry{
		ID:         auditID,
		ActorID:    actor,
		Action:     action,
		TargetType: "role",
		TargetID:   roleID,
		Metadata:   raw,
		CreatedAt:  r.now().UTC().Truncate(time.Millisecond),
	}); err != nil {
		r.logger.Warn("audit write failed", "action", action, "error", err)
	}
}

func validateRoleID(roleID string) error {
	if !roleIDPattern.MatchString(roleID) {
		return InvalidField("role_id", "must be a role ID with the role_ prefix")
	}
	return nil
}

func normalizeRoleName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	count := utf8.RuneCountInString(name)
	if count < 1 || count > maxRoleNameLength {
		return "", InvalidField("name", "must be 1-100 characters")
	}
	return name, nil
}

func normalizeRoleColor(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.ToLower(strings.TrimSpace(*raw))
	if !roleColorPattern.MatchString(value) {
		return nil, InvalidField("color", "must be a hex triplet such as #aabbcc")
	}
	return &value, nil
}

func validateRolePosition(position int) error {
	if position < 0 || position > maxRolePosition {
		return InvalidField("position", "must be between 0 and 1000")
	}
	return nil
}

func boolValue(value *bool) bool {
	return value != nil && *value
}
