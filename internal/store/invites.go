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
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

// ErrInvalidInvite is returned when an invite is unknown, expired, exhausted, or
// revoked. Callers map it to the protocol invalid_invite error.
var ErrInvalidInvite = errors.New("store: invite is unknown, expired, exhausted, or revoked")

const inviteColumns = `id, created_by, created_at, expires_at, max_uses, uses, revoked_at`

// Invite is the metadata for one invite. The raw code and its hash are never
// exposed through this struct; only the creation path stores the hash.
type Invite struct {
	ID        string
	CreatedBy *string
	CreatedAt time.Time
	ExpiresAt *time.Time
	MaxUses   int
	Uses      int
	RevokedAt *time.Time
}

// Active reports whether the invite can still be redeemed at now.
func (i Invite) Active(now time.Time) bool {
	if i.RevokedAt != nil {
		return false
	}
	if i.ExpiresAt != nil && !i.ExpiresAt.After(now) {
		return false
	}
	return i.MaxUses == 0 || i.Uses < i.MaxUses
}

// CreateInvite inserts an invite metadata row with its code hash.
func (s *Store) CreateInvite(ctx context.Context, invite Invite, codeHash []byte) error {
	if strings.TrimSpace(invite.ID) == "" {
		return errors.New("store: invite id is required")
	}
	if len(codeHash) != sha256.Size {
		return errors.New("store: invite code hash must be 32 bytes")
	}
	if invite.MaxUses < 0 || invite.Uses < 0 {
		return errors.New("store: invite use counts must not be negative")
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO invites (id, code_hash, created_by, created_at, expires_at, max_uses, uses, revoked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`,
		invite.ID,
		codeHash,
		nullableString(invite.CreatedBy),
		protocol.FormatTimestamp(invite.CreatedAt),
		nullableTime(invite.ExpiresAt),
		invite.MaxUses,
		invite.Uses,
		nullableTime(invite.RevokedAt),
	); err != nil {
		return fmt.Errorf("create invite: %w", err)
	}
	return nil
}

// ListInvites returns invites newest first, capped at limit.
func (s *Store) ListInvites(ctx context.Context, limit int) ([]Invite, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("store: invite list limit must be between 1 and 100")
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT `+inviteColumns+`
		FROM invites
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	invites := make([]Invite, 0, limit)
	for rows.Next() {
		invite, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		invites = append(invites, invite)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate invites: %w", err)
	}
	return invites, nil
}

// RevokeInvite marks an invite revoked and returns its metadata. Revocation is
// idempotent: an already-revoked invite keeps its original revoked_at.
func (s *Store) RevokeInvite(ctx context.Context, inviteID string, now time.Time) (Invite, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE invites
		SET revoked_at = COALESCE(revoked_at, ?)
		WHERE id = ?
	`, protocol.FormatTimestamp(now), inviteID)
	if err != nil {
		return Invite{}, fmt.Errorf("revoke invite: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Invite{}, fmt.Errorf("revoke invite rows affected: %w", err)
	}
	if affected != 1 {
		return Invite{}, ErrNotFound
	}

	invite, err := s.inviteByID(ctx, inviteID)
	if err != nil {
		return Invite{}, err
	}
	return invite, nil
}

func (s *Store) inviteByID(ctx context.Context, inviteID string) (Invite, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+inviteColumns+`
		FROM invites
		WHERE id = ?
	`, inviteID)
	return scanInvite(row)
}

type inviteScanner interface {
	Scan(dest ...any) error
}

func scanInvite(row inviteScanner) (Invite, error) {
	var (
		invite    Invite
		createdBy sql.NullString
		createdAt string
		expiresAt sql.NullString
		revokedAt sql.NullString
	)
	err := row.Scan(
		&invite.ID,
		&createdBy,
		&createdAt,
		&expiresAt,
		&invite.MaxUses,
		&invite.Uses,
		&revokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrNotFound
	}
	if err != nil {
		return Invite{}, fmt.Errorf("scan invite: %w", err)
	}

	invite.CreatedBy = nullableStringValue(createdBy)
	invite.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Invite{}, fmt.Errorf("parse invite created_at: %w", err)
	}
	if expiresAt.Valid {
		value, err := protocol.ParseTimestamp(expiresAt.String)
		if err != nil {
			return Invite{}, fmt.Errorf("parse invite expires_at: %w", err)
		}
		invite.ExpiresAt = &value
	}
	if revokedAt.Valid {
		value, err := protocol.ParseTimestamp(revokedAt.String)
		if err != nil {
			return Invite{}, fmt.Errorf("parse invite revoked_at: %w", err)
		}
		invite.RevokedAt = &value
	}
	return invite, nil
}
