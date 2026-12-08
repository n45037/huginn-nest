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
	"github.com/huginn/huginn-nest/internal/invite"
)

const inviteTestNestID = "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"

func createTestInvite(t *testing.T, st *Store, code string, createdAt time.Time, expiresAt *time.Time, maxUses int) Invite {
	t.Helper()
	inviteID, err := id.New("inv")
	if err != nil {
		t.Fatalf("invite id: %v", err)
	}
	record := Invite{
		ID:        inviteID,
		CreatedAt: createdAt,
		ExpiresAt: expiresAt,
		MaxUses:   maxUses,
	}
	if err := st.CreateInvite(context.Background(), record, invite.Hash(code)); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	return record
}

func registerWithInvite(t *testing.T, st *Store, key, username, challenge string, code string, now time.Time) error {
	t.Helper()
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
	var hash []byte
	if code != "" {
		hash = invite.Hash(code)
	}
	_, err = st.RegisterUser(context.Background(), NewUser{
		ID:          userID,
		PublicKey:   key,
		Username:    username,
		DisplayName: username,
		Challenge:   challenge,
		NestID:      inviteTestNestID,
		Now:         now,
		InviteHash:  hash,
	})
	return err
}

func TestInviteCreateListAndRevoke(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	first := createTestInvite(t, st, "first-code", authTestNow, nil, 1)
	second := createTestInvite(t, st, "second-code", authTestNow.Add(time.Second), nil, 0)

	list, err := st.ListInvites(ctx, 10)
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("invites = %d, want 2", len(list))
	}
	if list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("invites not newest first: %s, %s", list[0].ID, list[1].ID)
	}
	if !list[0].Active(authTestNow) || list[0].MaxUses != 0 {
		t.Fatalf("unlimited invite = %+v, want active with max_uses 0", list[0])
	}

	revoked, err := st.RevokeInvite(ctx, first.ID, authTestNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}
	if revoked.RevokedAt == nil {
		t.Fatal("revoked invite has nil revoked_at")
	}
	if revoked.Active(authTestNow.Add(time.Hour)) {
		t.Fatal("revoked invite is still active")
	}

	// Revocation is idempotent and keeps the first timestamp.
	again, err := st.RevokeInvite(ctx, first.ID, authTestNow.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("second RevokeInvite: %v", err)
	}
	if !again.RevokedAt.Equal(*revoked.RevokedAt) {
		t.Fatalf("revoked_at changed: %v != %v", again.RevokedAt, revoked.RevokedAt)
	}

	if _, err := st.RevokeInvite(ctx, "inv_missing", authTestNow); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RevokeInvite missing = %v, want ErrNotFound", err)
	}
}

func TestInviteActiveSemantics(t *testing.T) {
	now := authTestNow
	past := now.Add(-time.Minute)
	future := now.Add(time.Minute)
	revoked := now

	tests := []struct {
		name   string
		invite Invite
		want   bool
	}{
		{name: "never expires unlimited", invite: Invite{}, want: true},
		{name: "future expiry", invite: Invite{ExpiresAt: &future, MaxUses: 1}, want: true},
		{name: "expired", invite: Invite{ExpiresAt: &past, MaxUses: 1}, want: false},
		{name: "exhausted", invite: Invite{MaxUses: 1, Uses: 1}, want: false},
		{name: "under limit", invite: Invite{MaxUses: 2, Uses: 1}, want: true},
		{name: "revoked", invite: Invite{RevokedAt: &revoked}, want: false},
	}
	for _, test := range tests {
		if got := test.invite.Active(now); got != test.want {
			t.Errorf("%s: Active = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestInviteConsumedOnce(t *testing.T) {
	st := openMigratedStore(t)
	code := "single-use-code"
	record := createTestInvite(t, st, code, authTestNow, nil, 1)

	if err := registerWithInvite(t, st, testPublicKey("invite-a"), "invitea", challengeFor("invite-a"), code, authTestNow); err != nil {
		t.Fatalf("first registration: %v", err)
	}
	err := registerWithInvite(t, st, testPublicKey("invite-b"), "inviteb", challengeFor("invite-b"), code, authTestNow)
	if !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("second registration = %v, want ErrInvalidInvite", err)
	}

	list, err := st.ListInvites(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	if len(list) != 1 || list[0].ID != record.ID || list[0].Uses != 1 {
		t.Fatalf("invite after use = %+v", list)
	}
}

func TestInviteUnlimitedUses(t *testing.T) {
	st := openMigratedStore(t)
	code := "unlimited-code"
	createTestInvite(t, st, code, authTestNow, nil, 0)

	for i := 0; i < 3; i++ {
		key := testPublicKey("unlimited-" + string(rune('a'+i)))
		username := "unlimited" + string(rune('a'+i))
		if err := registerWithInvite(t, st, key, username, challengeFor("unlimited-challenge-"+string(rune('a'+i))), code, authTestNow); err != nil {
			t.Fatalf("registration %d: %v", i, err)
		}
	}
	list, err := st.ListInvites(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	if list[0].Uses != 3 {
		t.Fatalf("uses = %d, want 3", list[0].Uses)
	}
}

func TestInviteRejectsExpiredAndRevoked(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	expiredAt := authTestNow.Add(-time.Minute)

	createTestInvite(t, st, "expired-code", authTestNow.Add(-time.Hour), &expiredAt, 1)
	if err := registerWithInvite(t, st, testPublicKey("expired-user"), "expireduser", challengeFor("expired-user"), "expired-code", authTestNow); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("expired registration = %v, want ErrInvalidInvite", err)
	}

	revokedInvite := createTestInvite(t, st, "revoked-code", authTestNow, nil, 1)
	if _, err := st.RevokeInvite(ctx, revokedInvite.ID, authTestNow); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}
	if err := registerWithInvite(t, st, testPublicKey("revoked-user"), "revokeduser", challengeFor("revoked-user"), "revoked-code", authTestNow); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("revoked registration = %v, want ErrInvalidInvite", err)
	}

	if err := registerWithInvite(t, st, testPublicKey("unknown-user"), "unknownuser", challengeFor("unknown-user"), "no-such-code", authTestNow); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("unknown registration = %v, want ErrInvalidInvite", err)
	}
}

func TestInviteRollbackOnFailedRegistration(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	code := "rollback-code"
	record := createTestInvite(t, st, code, authTestNow, nil, 1)

	// Occupy the username without an invite.
	if err := registerWithInvite(t, st, testPublicKey("rollback-first"), "taken", challengeFor("rollback-first"), "", authTestNow); err != nil {
		t.Fatalf("seed registration: %v", err)
	}

	err := registerWithInvite(t, st, testPublicKey("rollback-second"), "taken", challengeFor("rollback-second"), code, authTestNow)
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("conflicting registration = %v, want ErrUsernameTaken", err)
	}

	list, err := st.ListInvites(ctx, 10)
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	for _, item := range list {
		if item.ID == record.ID && item.Uses != 0 {
			t.Fatalf("failed registration consumed the invite: uses = %d", item.Uses)
		}
	}

	if err := registerWithInvite(t, st, testPublicKey("rollback-third"), "available", challengeFor("rollback-third"), code, authTestNow); err != nil {
		t.Fatalf("registration after rollback: %v", err)
	}
}
