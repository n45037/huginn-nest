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
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

func newTestMembers(t *testing.T) (*Members, *store.Store) {
	t.Helper()
	_, st := newTestCommunity(t)
	return NewMembers(st, func() time.Time { return domainTestNow }), st
}

func seedDomainMember(t *testing.T, st *store.Store, username string, now time.Time) store.User {
	t.Helper()
	challenge := "challenge-" + username
	if err := st.CreateAuthChallenge(context.Background(), store.AuthChallenge{
		Challenge: challenge,
		PublicKey: "key-" + username,
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		CreatedAt: now,
		ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	user, err := st.RegisterUser(context.Background(), store.NewUser{
		ID:          userID,
		PublicKey:   "key-" + username,
		Username:    username,
		DisplayName: username,
		Challenge:   challenge,
		NestID:      "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Now:         now,
	})
	if err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}
	return user
}

func TestMembersListGetAndNickname(t *testing.T) {
	members, st := newTestMembers(t)
	ctx := context.Background()

	first := seedDomainMember(t, st, "ada", domainTestNow.Add(-2*time.Hour))
	second := seedDomainMember(t, st, "bob", domainTestNow.Add(-time.Hour))

	list, total, err := members.List(ctx, 0, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("list = %+v, total = %d", list, total)
	}

	member, err := members.Get(ctx, first.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !member.IsOwner || member.Nickname != nil {
		t.Fatalf("member = %+v", member)
	}

	nickname := "  Ace  "
	updated, err := members.UpdateNickname(ctx, first.ID, &nickname)
	if err != nil {
		t.Fatalf("UpdateNickname: %v", err)
	}
	if updated.Nickname == nil || *updated.Nickname != "Ace" {
		t.Fatalf("nickname = %v", updated.Nickname)
	}

	updated, err = members.UpdateNickname(ctx, first.ID, nil)
	if err != nil {
		t.Fatalf("clear nickname: %v", err)
	}
	if updated.Nickname != nil {
		t.Fatalf("cleared nickname = %v", *updated.Nickname)
	}
}

func TestMembersValidation(t *testing.T) {
	members, _ := newTestMembers(t)
	ctx := context.Background()
	validID := "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	missingID := "usr_01BX5ZZKBKACTAV9WEVGEMMVRY"

	if _, err := members.Get(ctx, "bogus"); err == nil {
		t.Fatal("Get accepted a malformed user ID")
	} else {
		wantDomainCode(t, err, "invalid_request")
	}
	if _, err := members.UpdateNickname(ctx, "bogus", nil); err == nil {
		t.Fatal("UpdateNickname accepted a malformed user ID")
	} else {
		wantDomainCode(t, err, "invalid_request")
	}

	for _, nickname := range []string{"", "   ", strings.Repeat("x", 65)} {
		value := nickname
		if _, err := members.UpdateNickname(ctx, validID, &value); err == nil {
			t.Errorf("UpdateNickname accepted %q", nickname)
		} else {
			wantDomainCode(t, err, "invalid_request")
		}
	}

	if _, _, err := members.List(ctx, -1, 10); err == nil {
		t.Fatal("List accepted a negative offset")
	} else {
		wantDomainCode(t, err, "invalid_request")
	}
	for _, limit := range []int{0, 101} {
		if _, _, err := members.List(ctx, 0, limit); err == nil {
			t.Errorf("List accepted limit %d", limit)
		} else {
			wantDomainCode(t, err, "invalid_request")
		}
	}

	if _, err := members.Get(ctx, missingID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing = %v, want ErrNotFound", err)
	}
	if _, err := members.UpdateNickname(ctx, missingID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateNickname missing = %v, want ErrNotFound", err)
	}
}
