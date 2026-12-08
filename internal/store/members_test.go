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
	"errors"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/protocol"
)

func seedMember(t *testing.T, st *Store, key, username string, now time.Time) User {
	t.Helper()
	challenge := challengeFor("member-" + username)
	if err := st.CreateAuthChallenge(context.Background(), AuthChallenge{
		Challenge: challenge,
		PublicKey: key,
		NestID:    inviteTestNestID,
		CreatedAt: now,
		ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	user, err := st.RegisterUser(context.Background(), NewUser{
		ID:          userID,
		PublicKey:   key,
		Username:    username,
		DisplayName: username,
		Challenge:   challenge,
		NestID:      inviteTestNestID,
		Now:         now,
	})
	if err != nil {
		t.Fatalf("RegisterUser %s: %v", username, err)
	}
	return user
}

func TestMemberStoreListGetAndNickname(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	first := seedMember(t, st, testPublicKey("member-ada"), "ada", authTestNow.Add(-2*time.Hour))
	second := seedMember(t, st, testPublicKey("member-bob"), "bob", authTestNow.Add(-time.Hour))

	members, total, err := st.ListMembers(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if total != 2 || len(members) != 2 {
		t.Fatalf("members = %d/%d, want 2/2", len(members), total)
	}
	if members[0].ID != first.ID || members[1].ID != second.ID {
		t.Fatalf("member order = %s, %s", members[0].ID, members[1].ID)
	}
	if !members[0].IsOwner || members[1].IsOwner {
		t.Fatalf("owner flags = %v, %v", members[0].IsOwner, members[1].IsOwner)
	}
	if members[0].Nickname != nil || members[0].Roles == nil || len(members[0].Roles) != 0 {
		t.Fatalf("default member = %+v", members[0])
	}
	if !members[0].CreatedAt.Equal(authTestNow.Add(-2 * time.Hour)) {
		t.Fatalf("created_at = %s", members[0].CreatedAt)
	}

	page, total, err := st.ListMembers(ctx, 1, 1)
	if err != nil {
		t.Fatalf("ListMembers page: %v", err)
	}
	if total != 2 || len(page) != 1 || page[0].ID != second.ID {
		t.Fatalf("page = %+v, total = %d", page, total)
	}

	nickname := "  Ace  "
	updated, err := st.UpdateMemberNickname(ctx, first.ID, &nickname, authTestNow)
	if err != nil {
		t.Fatalf("UpdateMemberNickname: %v", err)
	}
	if updated.Nickname == nil || *updated.Nickname != "  Ace  " {
		t.Fatalf("nickname = %v", updated.Nickname)
	}

	updated, err = st.UpdateMemberNickname(ctx, first.ID, nil, authTestNow)
	if err != nil {
		t.Fatalf("clear nickname: %v", err)
	}
	if updated.Nickname != nil {
		t.Fatalf("cleared nickname = %v", *updated.Nickname)
	}

	missingID := "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	if _, err := st.GetMember(ctx, missingID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetMember missing = %v, want ErrNotFound", err)
	}
	if _, err := st.UpdateMemberNickname(ctx, missingID, nil, authTestNow); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateMemberNickname missing = %v, want ErrNotFound", err)
	}
}

func TestMemberStoreTimeoutProjection(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("member-timeout"), "timeout", authTestNow)

	timeout := authTestNow.Add(30 * time.Minute)
	if _, err := st.db.ExecContext(ctx,
		`UPDATE users SET timeout_until = ? WHERE id = ?`,
		protocol.FormatTimestamp(timeout), user.ID,
	); err != nil {
		t.Fatalf("set timeout: %v", err)
	}
	member, err := st.GetMember(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetMember: %v", err)
	}
	if member.TimeoutUntil == nil || !member.TimeoutUntil.Equal(timeout) {
		t.Fatalf("timeout_until = %v, want %s", member.TimeoutUntil, timeout)
	}
}
