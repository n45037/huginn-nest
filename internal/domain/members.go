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
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/huginn/huginn-nest/internal/store"
)

const maxNicknameLength = 64

var userIDPattern = regexp.MustCompile(`^usr_[0-9A-HJKMNP-TV-Z]{26}$`)

// MemberStore is the persistence surface for nest members.
type MemberStore interface {
	ListMembers(ctx context.Context, offset, limit int) ([]store.Member, int64, error)
	GetMember(ctx context.Context, userID string) (store.Member, error)
	UpdateMemberNickname(ctx context.Context, userID string, nickname *string, now time.Time) (store.Member, error)
}

// Members implements member listing, lookup, and nickname updates.
type Members struct {
	store MemberStore
	now   func() time.Time
}

// NewMembers builds the member service. A nil clock uses time.Now.
func NewMembers(store MemberStore, now func() time.Time) *Members {
	if now == nil {
		now = time.Now
	}
	return &Members{store: store, now: now}
}

// List returns a validated page ordered by join time.
func (m *Members) List(ctx context.Context, offset, limit int) ([]store.Member, int64, error) {
	if offset < 0 {
		return nil, 0, InvalidField("cursor", "must not point before the first item")
	}
	if limit < 1 || limit > 100 {
		return nil, 0, InvalidField("limit", "must be between 1 and 100")
	}
	members, total, err := m.store.ListMembers(ctx, offset, limit)
	if err != nil {
		return nil, 0, Internal(err)
	}
	return members, total, nil
}

// Get returns one member.
func (m *Members) Get(ctx context.Context, userID string) (store.Member, error) {
	if err := validateUserID(userID); err != nil {
		return store.Member{}, err
	}
	member, err := m.store.GetMember(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Member{}, ErrNotFound
	}
	if err != nil {
		return store.Member{}, Internal(err)
	}
	return member, nil
}

// UpdateNickname sets or clears a member nickname. A nil nickname clears it.
func (m *Members) UpdateNickname(ctx context.Context, userID string, nickname *string) (store.Member, error) {
	if err := validateUserID(userID); err != nil {
		return store.Member{}, err
	}
	normalized, err := normalizeNickname(nickname)
	if err != nil {
		return store.Member{}, err
	}
	member, err := m.store.UpdateMemberNickname(ctx, userID, normalized, m.now().UTC().Truncate(time.Millisecond))
	if errors.Is(err, store.ErrNotFound) {
		return store.Member{}, ErrNotFound
	}
	if err != nil {
		return store.Member{}, Internal(err)
	}
	return member, nil
}

func normalizeNickname(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*raw)
	count := utf8.RuneCountInString(value)
	if count < 1 || count > maxNicknameLength {
		return nil, InvalidField("nickname", "must be 1-64 characters")
	}
	return &value, nil
}

func validateUserID(userID string) error {
	if !userIDPattern.MatchString(userID) {
		return InvalidField("user_id", "must be a user ID with the usr_ prefix")
	}
	return nil
}
