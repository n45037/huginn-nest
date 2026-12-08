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
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

// DefaultRoleID is the stable ID of the implicit @everyone role seeded by
// migration 0006. It is the same value in every nest.
const DefaultRoleID = "role_01ARZ3NDEKTSV4RRFFQ69G5FAV"

// DefaultRolePermissions is the seeded baseline: VIEW_CHANNEL | SEND_MESSAGES.
const DefaultRolePermissions uint64 = 3

var (
	// ErrDefaultRole means the operation is not allowed on the @everyone role.
	ErrDefaultRole = errors.New("store: default role cannot be changed")
)

const roleColumns = `id, name, color, permissions, position, hoist, mentionable,
	is_default, created_at, updated_at`

// Role is a nest role. Permissions is the full unsigned 64-bit bitfield.
type Role struct {
	ID          string
	Name        string
	Color       *string
	Permissions uint64
	Position    int
	Hoist       bool
	Mentionable bool
	IsDefault   bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RolePatch is a partial role update. ColorSet distinguishes an omitted color
// from an explicit null that clears it.
type RolePatch struct {
	Name        *string
	ColorSet    bool
	Color       *string
	Permissions *uint64
	Position    *int
	Hoist       *bool
	Mentionable *bool
}

// RoleOverwrite is a role-level channel overwrite.
type RoleOverwrite struct {
	RoleID string
	Allow  uint64
	Deny   uint64
}

// MemberOverwrite is a member-level channel overwrite.
type MemberOverwrite struct {
	UserID string
	Allow  uint64
	Deny   uint64
}

// CreateRole inserts a role.
func (s *Store) CreateRole(ctx context.Context, role Role) (Role, error) {
	now := protocol.FormatTimestamp(role.CreatedAt)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO roles (
			id, name, color, permissions, position, hoist, mentionable,
			is_default, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		role.ID,
		role.Name,
		nullableString(role.Color),
		strconv.FormatUint(role.Permissions, 10),
		role.Position,
		role.Hoist,
		role.Mentionable,
		role.IsDefault,
		now,
		now,
	); err != nil {
		return Role{}, fmt.Errorf("create role: %w", err)
	}
	return role, nil
}

// ListRoles returns a page ordered by descending position and total count.
func (s *Store) ListRoles(ctx context.Context, offset, limit int) ([]Role, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM roles`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count roles: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT `+roleColumns+`
		FROM roles
		ORDER BY position DESC, id ASC
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list roles: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	roles := make([]Role, 0, limit)
	for rows.Next() {
		role, err := scanRole(rows)
		if err != nil {
			return nil, 0, err
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate roles: %w", err)
	}
	return roles, total, nil
}

// ListAllRoles returns every role ordered by descending position. The
// permission resolver uses it as its cached snapshot.
func (s *Store) ListAllRoles(ctx context.Context) ([]Role, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+roleColumns+`
		FROM roles
		ORDER BY position DESC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list all roles: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	roles := make([]Role, 0, 8)
	for rows.Next() {
		role, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate all roles: %w", err)
	}
	return roles, nil
}

// GetRole returns one role.
func (s *Store) GetRole(ctx context.Context, roleID string) (Role, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+roleColumns+`
		FROM roles
		WHERE id = ?
	`, roleID)
	return scanRole(row)
}

// UpdateRole applies a partial update and returns the role.
func (s *Store) UpdateRole(ctx context.Context, roleID string, patch RolePatch, now time.Time) (Role, error) {
	role, err := s.GetRole(ctx, roleID)
	if err != nil {
		return Role{}, err
	}
	if patch.Name != nil {
		role.Name = *patch.Name
	}
	if patch.ColorSet {
		role.Color = patch.Color
	}
	if patch.Permissions != nil {
		role.Permissions = *patch.Permissions
	}
	if patch.Position != nil {
		role.Position = *patch.Position
	}
	if patch.Hoist != nil {
		role.Hoist = *patch.Hoist
	}
	if patch.Mentionable != nil {
		role.Mentionable = *patch.Mentionable
	}

	if _, err := s.db.ExecContext(ctx, `
		UPDATE roles
		SET name = ?, color = ?, permissions = ?, position = ?, hoist = ?,
		    mentionable = ?, updated_at = ?
		WHERE id = ?
	`,
		role.Name,
		nullableString(role.Color),
		strconv.FormatUint(role.Permissions, 10),
		role.Position,
		role.Hoist,
		role.Mentionable,
		protocol.FormatTimestamp(now),
		roleID,
	); err != nil {
		return Role{}, fmt.Errorf("update role: %w", err)
	}
	role.UpdatedAt = now.UTC()
	return role, nil
}

// DeleteRole removes a non-default role. Member assignments and channel
// overwrites cascade.
func (s *Store) DeleteRole(ctx context.Context, roleID string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM roles WHERE id = ? AND is_default = 0`, roleID)
	if err != nil {
		return fmt.Errorf("delete role: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("role delete rows affected: %w", err)
	}
	if affected == 1 {
		return nil
	}

	role, err := s.GetRole(ctx, roleID)
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if role.IsDefault {
		return ErrDefaultRole
	}
	return ErrNotFound
}

// NextRolePosition returns the append position, capped at the protocol maximum.
func (s *Store) NextRolePosition(ctx context.Context) (int, error) {
	return s.nextPosition(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM roles`)
}

// MemberRoleIDs returns the assigned role IDs for one member, ordered by
// descending role position. The default role is implicit and never included.
func (s *Store) MemberRoleIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT mr.role_id
		FROM member_roles mr
		JOIN roles r ON r.id = mr.role_id
		WHERE mr.user_id = ?
		ORDER BY r.position DESC, mr.role_id ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list member role ids: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	ids := make([]string, 0, 4)
	for rows.Next() {
		var roleID string
		if err := rows.Scan(&roleID); err != nil {
			return nil, fmt.Errorf("scan member role id: %w", err)
		}
		ids = append(ids, roleID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate member role ids: %w", err)
	}
	return ids, nil
}

// ListMemberRoles returns the assigned roles for one member.
func (s *Store) ListMemberRoles(ctx context.Context, userID string) ([]Role, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+roleColumns+`
		FROM roles r
		JOIN member_roles mr ON mr.role_id = r.id
		WHERE mr.user_id = ?
		ORDER BY r.position DESC, r.id ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list member roles: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	roles := make([]Role, 0, 4)
	for rows.Next() {
		role, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate member roles: %w", err)
	}
	return roles, nil
}

// AddMemberRole assigns a non-default role. Re-adding an existing assignment is
// a no-op.
func (s *Store) AddMemberRole(ctx context.Context, userID, roleID string) error {
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	role, err := s.GetRole(ctx, roleID)
	if err != nil {
		return err
	}
	if role.IsDefault {
		return ErrDefaultRole
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO member_roles (user_id, role_id) VALUES (?, ?)
		ON CONFLICT(user_id, role_id) DO NOTHING
	`, userID, roleID); err != nil {
		return fmt.Errorf("add member role: %w", err)
	}
	return nil
}

// RemoveMemberRole removes an assignment. Removing an absent assignment is a
// no-op; removing the implicit default role is rejected.
func (s *Store) RemoveMemberRole(ctx context.Context, userID, roleID string) error {
	if roleID == DefaultRoleID {
		return ErrDefaultRole
	}
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM member_roles WHERE user_id = ? AND role_id = ?
	`, userID, roleID); err != nil {
		return fmt.Errorf("remove member role: %w", err)
	}
	return nil
}

// ListChannelRoleOverwrites returns role overwrites for one channel.
func (s *Store) ListChannelRoleOverwrites(ctx context.Context, channelID string) ([]RoleOverwrite, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT role_id, allow, deny
		FROM channel_role_overwrites
		WHERE channel_id = ?
		ORDER BY role_id ASC
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("list channel role overwrites: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	overwrites := make([]RoleOverwrite, 0, 4)
	for rows.Next() {
		var (
			overwrite RoleOverwrite
			allow     string
			deny      string
		)
		if err := rows.Scan(&overwrite.RoleID, &allow, &deny); err != nil {
			return nil, fmt.Errorf("scan channel role overwrite: %w", err)
		}
		overwrite.Allow, err = parsePermissionText(allow)
		if err != nil {
			return nil, err
		}
		overwrite.Deny, err = parsePermissionText(deny)
		if err != nil {
			return nil, err
		}
		overwrites = append(overwrites, overwrite)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate channel role overwrites: %w", err)
	}
	return overwrites, nil
}

// SetChannelRoleOverwrite inserts or replaces a role overwrite.
func (s *Store) SetChannelRoleOverwrite(ctx context.Context, channelID, roleID string, allow, deny uint64) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO channel_role_overwrites (channel_id, role_id, allow, deny)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(channel_id, role_id) DO UPDATE SET
			allow = excluded.allow, deny = excluded.deny
	`, channelID, roleID, strconv.FormatUint(allow, 10), strconv.FormatUint(deny, 10)); err != nil {
		return fmt.Errorf("set channel role overwrite: %w", err)
	}
	return nil
}

// DeleteChannelRoleOverwrite removes a role overwrite.
func (s *Store) DeleteChannelRoleOverwrite(ctx context.Context, channelID, roleID string) error {
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM channel_role_overwrites WHERE channel_id = ? AND role_id = ?
	`, channelID, roleID); err != nil {
		return fmt.Errorf("delete channel role overwrite: %w", err)
	}
	return nil
}

// ListChannelMemberOverwrites returns member overwrites for one channel.
func (s *Store) ListChannelMemberOverwrites(ctx context.Context, channelID string) ([]MemberOverwrite, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, allow, deny
		FROM channel_member_overwrites
		WHERE channel_id = ?
		ORDER BY user_id ASC
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("list channel member overwrites: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	overwrites := make([]MemberOverwrite, 0, 4)
	for rows.Next() {
		var (
			overwrite MemberOverwrite
			allow     string
			deny      string
		)
		if err := rows.Scan(&overwrite.UserID, &allow, &deny); err != nil {
			return nil, fmt.Errorf("scan channel member overwrite: %w", err)
		}
		overwrite.Allow, err = parsePermissionText(allow)
		if err != nil {
			return nil, err
		}
		overwrite.Deny, err = parsePermissionText(deny)
		if err != nil {
			return nil, err
		}
		overwrites = append(overwrites, overwrite)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate channel member overwrites: %w", err)
	}
	return overwrites, nil
}

// SetChannelMemberOverwrite inserts or replaces a member overwrite.
func (s *Store) SetChannelMemberOverwrite(ctx context.Context, channelID, userID string, allow, deny uint64) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO channel_member_overwrites (channel_id, user_id, allow, deny)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(channel_id, user_id) DO UPDATE SET
			allow = excluded.allow, deny = excluded.deny
	`, channelID, userID, strconv.FormatUint(allow, 10), strconv.FormatUint(deny, 10)); err != nil {
		return fmt.Errorf("set channel member overwrite: %w", err)
	}
	return nil
}

// DeleteChannelMemberOverwrite removes a member overwrite.
func (s *Store) DeleteChannelMemberOverwrite(ctx context.Context, channelID, userID string) error {
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM channel_member_overwrites WHERE channel_id = ? AND user_id = ?
	`, channelID, userID); err != nil {
		return fmt.Errorf("delete channel member overwrite: %w", err)
	}
	return nil
}

// AuditEntry is one internal audit row. Metadata is an optional JSON object.
type AuditEntry struct {
	ID         string
	ActorID    *string
	Action     string
	TargetType string
	TargetID   string
	Metadata   json.RawMessage
	CreatedAt  time.Time
}

// InsertAudit records an administrative action. There is no HTTP surface.
func (s *Store) InsertAudit(ctx context.Context, entry AuditEntry) error {
	var metadata any
	if len(entry.Metadata) > 0 {
		metadata = string(entry.Metadata)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log (
			id, actor_id, action, target_type, target_id, metadata, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		entry.ID,
		nullableString(entry.ActorID),
		entry.Action,
		nullIfEmpty(entry.TargetType),
		nullIfEmpty(entry.TargetID),
		metadata,
		protocol.FormatTimestamp(entry.CreatedAt),
	); err != nil {
		return fmt.Errorf("insert audit: %w", err)
	}
	return nil
}

// ListAudit returns audit rows newest first.
func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("store: audit list limit must be between 1 and 100")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, actor_id, action, target_type, target_id, metadata, created_at
		FROM audit_log
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	entries := make([]AuditEntry, 0, limit)
	for rows.Next() {
		var (
			entry      AuditEntry
			actorID    sql.NullString
			targetType sql.NullString
			targetID   sql.NullString
			metadata   sql.NullString
			createdAt  string
		)
		if err := rows.Scan(
			&entry.ID, &actorID, &entry.Action, &targetType, &targetID,
			&metadata, &createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan audit: %w", err)
		}
		entry.ActorID = nullableStringValue(actorID)
		entry.TargetType = targetType.String
		entry.TargetID = targetID.String
		if metadata.Valid {
			entry.Metadata = json.RawMessage(metadata.String)
		}
		entry.CreatedAt, err = protocol.ParseTimestamp(createdAt)
		if err != nil {
			return nil, fmt.Errorf("parse audit created_at: %w", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit: %w", err)
	}
	return entries, nil
}

func (s *Store) requireUser(ctx context.Context, userID string) error {
	var exists bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)`, userID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check user: %w", err)
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

func scanRole(row rowScanner) (Role, error) {
	var (
		role        Role
		color       sql.NullString
		permissions string
		hoist       int
		mentionable int
		isDefault   int
		createdAt   string
		updatedAt   string
	)
	err := row.Scan(
		&role.ID,
		&role.Name,
		&color,
		&permissions,
		&role.Position,
		&hoist,
		&mentionable,
		&isDefault,
		&createdAt,
		&updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Role{}, ErrNotFound
	}
	if err != nil {
		return Role{}, fmt.Errorf("scan role: %w", err)
	}
	role.Color = nullableStringValue(color)
	role.Permissions, err = parsePermissionText(permissions)
	if err != nil {
		return Role{}, err
	}
	role.Hoist = hoist == 1
	role.Mentionable = mentionable == 1
	role.IsDefault = isDefault == 1
	role.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Role{}, fmt.Errorf("parse role created_at: %w", err)
	}
	role.UpdatedAt, err = protocol.ParseTimestamp(updatedAt)
	if err != nil {
		return Role{}, fmt.Errorf("parse role updated_at: %w", err)
	}
	return role, nil
}

func parsePermissionText(raw string) (uint64, error) {
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse permission bitfield: %w", err)
	}
	return value, nil
}

// memberRoleIDsForUsers hydrates member role IDs for a page of members.
func (s *Store) memberRoleIDsForUsers(ctx context.Context, userIDs []string) (map[string][]string, error) {
	result := make(map[string][]string, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(userIDs)), ",")
	args := make([]any, 0, len(userIDs))
	for _, userID := range userIDs {
		args = append(args, userID)
	}
	// Placeholders are generated from a slice length; values stay parameterized.
	// #nosec G202 -- placeholders are generated from a slice length; values stay parameterized.
	rows, err := s.db.QueryContext(ctx, `
		SELECT mr.user_id, mr.role_id
		FROM member_roles mr
		JOIN roles r ON r.id = mr.role_id
		WHERE mr.user_id IN (`+placeholders+`)
		ORDER BY r.position DESC, mr.role_id ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list member role ids: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	for rows.Next() {
		var userID, roleID string
		if err := rows.Scan(&userID, &roleID); err != nil {
			return nil, fmt.Errorf("scan member role id: %w", err)
		}
		result[userID] = append(result[userID], roleID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate member role ids: %w", err)
	}
	return result, nil
}
