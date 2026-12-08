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
	"errors"
	"fmt"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

const memberColumns = `u.id, u.display_name, u.avatar_url, u.created_at,
	u.nickname, u.timeout_until, u.is_owner`

// Member is a user's membership projection in this nest. Role assignment is
// read-only until N07, so Roles is always an empty slice today.
type Member struct {
	ID           string
	DisplayName  string
	AvatarURL    *string
	CreatedAt    time.Time
	Nickname     *string
	TimeoutUntil *time.Time
	Roles        []string
	IsOwner      bool
}

// ListMembers returns a page ordered by join time and the total member count.
func (s *Store) ListMembers(ctx context.Context, offset, limit int) ([]Member, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count members: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT `+memberColumns+`
		FROM users u
		ORDER BY u.created_at ASC, u.id ASC
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list members: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	members := make([]Member, 0, limit)
	for rows.Next() {
		member, err := scanMember(rows)
		if err != nil {
			return nil, 0, err
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate members: %w", err)
	}

	userIDs := make([]string, 0, len(members))
	for _, member := range members {
		userIDs = append(userIDs, member.ID)
	}
	roleIDs, err := s.memberRoleIDsForUsers(ctx, userIDs)
	if err != nil {
		return nil, 0, err
	}
	for i := range members {
		if ids := roleIDs[members[i].ID]; len(ids) > 0 {
			members[i].Roles = ids
		}
	}
	return members, total, nil
}

// GetMember returns one member by user ID.
func (s *Store) GetMember(ctx context.Context, userID string) (Member, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+memberColumns+`
		FROM users u
		WHERE u.id = ?
	`, userID)
	member, err := scanMember(row)
	if err != nil {
		return Member{}, err
	}
	roleIDs, err := s.MemberRoleIDs(ctx, userID)
	if err != nil {
		return Member{}, err
	}
	if len(roleIDs) > 0 {
		member.Roles = roleIDs
	}
	return member, nil
}

// UpdateMemberNickname sets or clears a member nickname and returns the updated
// projection.
func (s *Store) UpdateMemberNickname(ctx context.Context, userID string, nickname *string, now time.Time) (Member, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE users
		SET nickname = ?, updated_at = ?
		WHERE id = ?
	`, nullableString(nickname), protocol.FormatTimestamp(now), userID)
	if err != nil {
		return Member{}, fmt.Errorf("update member nickname: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Member{}, fmt.Errorf("member nickname rows affected: %w", err)
	}
	if affected != 1 {
		return Member{}, ErrNotFound
	}
	return s.GetMember(ctx, userID)
}

type memberScanner interface {
	Scan(dest ...any) error
}

func scanMember(row memberScanner) (Member, error) {
	var (
		member       Member
		avatarURL    sql.NullString
		createdAt    string
		nickname     sql.NullString
		timeoutUntil sql.NullString
		isOwner      int
	)
	err := row.Scan(
		&member.ID,
		&member.DisplayName,
		&avatarURL,
		&createdAt,
		&nickname,
		&timeoutUntil,
		&isOwner,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, fmt.Errorf("scan member: %w", err)
	}

	member.AvatarURL = nullableStringValue(avatarURL)
	member.Nickname = nullableStringValue(nickname)
	member.Roles = []string{}
	member.IsOwner = isOwner == 1
	member.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Member{}, fmt.Errorf("parse member created_at: %w", err)
	}
	if timeoutUntil.Valid {
		value, err := protocol.ParseTimestamp(timeoutUntil.String)
		if err != nil {
			return Member{}, fmt.Errorf("parse member timeout_until: %w", err)
		}
		member.TimeoutUntil = &value
	}
	return member, nil
}
