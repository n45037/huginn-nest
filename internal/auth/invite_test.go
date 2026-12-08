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

package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/invite"
	"github.com/huginn/huginn-nest/internal/store"
)

func newInviteTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnv(t, false, func(cfg *Config) {
		cfg.InviteRequired = true
	})
}

func createTestInvite(t *testing.T, env *testEnv, code string, expiresAt *time.Time, maxUses int) store.Invite {
	t.Helper()
	inviteID, err := id.New("inv")
	if err != nil {
		t.Fatalf("invite id: %v", err)
	}
	record := store.Invite{
		ID:        inviteID,
		CreatedAt: testNow,
		ExpiresAt: expiresAt,
		MaxUses:   maxUses,
	}
	if err := env.store.CreateInvite(context.Background(), record, invite.Hash(code)); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	return record
}

func newUserKey(t *testing.T, seed byte) (ed25519.PrivateKey, string) {
	t.Helper()
	private := ed25519.NewKeyFromSeed(bytesOf(seed))
	public := base64.RawURLEncoding.EncodeToString(private.Public().(ed25519.PublicKey))
	return private, public
}

func registerWithCode(t *testing.T, env *testEnv, private ed25519.PrivateKey, public, username, code string) (TokenPair, error) {
	t.Helper()
	result := env.challenge(t, public)
	signature := ed25519.Sign(private, canonicalAuthBytes(env.service.nestID, result.Challenge))
	return env.service.Register(context.Background(), RegisterInput{
		PublicKey:   public,
		Challenge:   result.Challenge,
		Signature:   base64.RawURLEncoding.EncodeToString(signature),
		Username:    username,
		DisplayName: "Test User",
		InviteCode:  code,
	}, "192.0.2.10", "req-invite")
}

func TestInviteModeRequiresCode(t *testing.T) {
	env := newInviteTestEnv(t)

	_, err := registerWithCode(t, env, env.private, env.public, "ada", "")
	if !IsCode(err, "registration_closed") {
		t.Fatalf("register without invite = %v, want registration_closed", err)
	}
	var authErr *Error
	if !errors.As(err, &authErr) {
		t.Fatalf("error type = %T, want *auth.Error", err)
	}
	details, ok := authErr.Details.(map[string]any)
	if !ok || details["invite_required"] != true {
		t.Fatalf("details = %#v, want invite_required=true", authErr.Details)
	}

	createTestInvite(t, env, "valid-code", nil, 1)
	if _, err := registerWithCode(t, env, env.private, env.public, "ada", "  valid-code  "); err != nil {
		t.Fatalf("register with invite: %v", err)
	}
}

func TestInviteModeRejectsBadCodes(t *testing.T) {
	env := newInviteTestEnv(t)
	expiredAt := testNow.Add(-time.Minute)
	createTestInvite(t, env, "expired-code", &expiredAt, 1)
	revoked := createTestInvite(t, env, "revoked-code", nil, 1)
	if _, err := env.store.RevokeInvite(context.Background(), revoked.ID, testNow); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}

	tests := []struct {
		name string
		code string
	}{
		{name: "unknown", code: "no-such-code"},
		{name: "expired", code: "expired-code"},
		{name: "revoked", code: "revoked-code"},
	}
	for i, test := range tests {
		private, public := newUserKey(t, byte(10+i))
		username := "bad" + string(rune('a'+i))
		_, err := registerWithCode(t, env, private, public, username, test.code)
		if !IsCode(err, "invalid_invite") {
			t.Errorf("%s: error = %v, want invalid_invite", test.name, err)
		}
	}
}

func TestInviteModeConsumesOnceAndRollsBack(t *testing.T) {
	env := newInviteTestEnv(t)
	createTestInvite(t, env, "seed-code", nil, 1)
	if _, err := registerWithCode(t, env, env.private, env.public, "taken", "seed-code"); err != nil {
		t.Fatalf("seed registration: %v", err)
	}

	record := createTestInvite(t, env, "retry-code", nil, 1)
	private, public := newUserKey(t, 42)
	_, err := registerWithCode(t, env, private, public, "taken", "retry-code")
	if !IsCode(err, "username_taken") {
		t.Fatalf("conflicting registration = %v, want username_taken", err)
	}

	list, err := env.store.ListInvites(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	for _, item := range list {
		if item.ID == record.ID && item.Uses != 0 {
			t.Fatalf("failed registration consumed the invite: uses = %d", item.Uses)
		}
	}

	if _, err := registerWithCode(t, env, private, public, "fresh", "retry-code"); err != nil {
		t.Fatalf("registration after rollback: %v", err)
	}
	private, public = newUserKey(t, 43)
	if _, err := registerWithCode(t, env, private, public, "another", "retry-code"); !IsCode(err, "invalid_invite") {
		t.Fatalf("reused invite = %v, want invalid_invite", err)
	}
}

func TestOpenModeIgnoresInviteCode(t *testing.T) {
	env := newTestEnv(t, true, nil)
	if _, err := registerWithCode(t, env, env.private, env.public, "ada", "not-a-real-code"); err != nil {
		t.Fatalf("open registration with a code: %v", err)
	}
}

func TestClosedModeRejectsInvite(t *testing.T) {
	env := newTestEnv(t, false, nil)
	createTestInvite(t, env, "valid-code", nil, 1)
	_, err := registerWithCode(t, env, env.private, env.public, "ada", "valid-code")
	if !IsCode(err, "registration_closed") {
		t.Fatalf("closed registration = %v, want registration_closed", err)
	}
}

func TestInviteModeRateLimitsMissingCodes(t *testing.T) {
	env := newTestEnv(t, false, func(cfg *Config) {
		cfg.InviteRequired = true
		cfg.RegistrationLimitPerHour = 1
	})

	_, err := registerWithCode(t, env, env.private, env.public, "ada", "")
	if !IsCode(err, "registration_closed") {
		t.Fatalf("first missing invite = %v, want registration_closed", err)
	}
	_, err = registerWithCode(t, env, env.private, env.public, "ada", "")
	if !IsCode(err, "rate_limited") {
		t.Fatalf("second missing invite = %v, want rate_limited", err)
	}
}

func TestAuthConfigRejectsOpenAndInvite(t *testing.T) {
	_, err := New(Config{
		NestID:           "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		RegistrationOpen: true,
		InviteRequired:   true,
	})
	if err == nil {
		t.Fatal("New accepted open + invite-only configuration")
	}
}
