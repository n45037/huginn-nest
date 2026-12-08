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
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/protocol"
)

var authTestNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func challengeFor(label string) string {
	if len(label) >= 43 {
		return label[:43]
	}
	return label + strings.Repeat("A", 43-len(label))
}

func testPublicKey(label string) string {
	return challengeFor(label)
}

func registerTestUser(t *testing.T, st *Store, key, username string) User {
	t.Helper()
	ctx := context.Background()

	challenge := challengeFor("c-" + username)
	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		Challenge: challenge,
		PublicKey: key,
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		CreatedAt: authTestNow,
		ExpiresAt: authTestNow.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}

	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	user, err := st.RegisterUser(ctx, NewUser{
		ID:          userID,
		PublicKey:   key,
		Username:    username,
		DisplayName: strings.ToUpper(username[:1]) + username[1:],
		Challenge:   challenge,
		NestID:      "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Now:         authTestNow,
	})
	if err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}
	return user
}

func createTestSession(t *testing.T, st *Store, user User, familyID, tokenID string, hash []byte, expires time.Time) {
	t.Helper()
	if err := st.CreateAuthSession(context.Background(), TokenFamily{
		ID:        familyID,
		UserID:    user.ID,
		CreatedAt: authTestNow,
	}, RefreshToken{
		ID:        tokenID,
		FamilyID:  familyID,
		UserID:    user.ID,
		TokenHash: hash,
		CreatedAt: authTestNow,
		ExpiresAt: expires,
	}); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
}

func TestAuthChallengeSingleUse(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	key := testPublicKey("challenge-key")
	challenge := challengeFor("challenge-single-use")

	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		Challenge: challenge,
		PublicKey: key,
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		CreatedAt: authTestNow,
		ExpiresAt: authTestNow.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}

	used, err := st.ConsumeAuthChallenge(ctx, challenge, key, "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV", authTestNow)
	if err != nil || !used {
		t.Fatalf("first consume = %v, %v; want true, nil", used, err)
	}
	used, err = st.ConsumeAuthChallenge(ctx, challenge, key, "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV", authTestNow)
	if err != nil || used {
		t.Fatalf("second consume = %v, %v; want false, nil", used, err)
	}
}

func TestAuthChallengeBindingAndExpiry(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	key := testPublicKey("binding-key")
	nestID := "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"

	tests := []struct {
		name      string
		publicKey string
		nestID    string
		now       time.Time
	}{
		{name: "different key", publicKey: testPublicKey("other-key"), nestID: nestID, now: authTestNow},
		{name: "different nest", publicKey: key, nestID: "nst_01ARZ3NDEKTSV4RRFFQ69G5FAW", now: authTestNow},
		{name: "expired", publicKey: key, nestID: nestID, now: authTestNow.Add(2 * time.Minute)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			challenge := challengeFor("binding-" + tt.name)
			if err := st.CreateAuthChallenge(ctx, AuthChallenge{
				Challenge: challenge,
				PublicKey: key,
				NestID:    nestID,
				CreatedAt: authTestNow,
				ExpiresAt: authTestNow.Add(time.Minute),
			}); err != nil {
				t.Fatalf("CreateAuthChallenge: %v", err)
			}

			used, err := st.ConsumeAuthChallenge(ctx, challenge, tt.publicKey, tt.nestID, tt.now)
			if err != nil {
				t.Fatalf("ConsumeAuthChallenge: %v", err)
			}
			if used {
				t.Fatal("challenge was accepted despite a binding or expiry mismatch")
			}
		})
	}
}

func TestRegisterUserIsAtomicWithChallenge(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	key := testPublicKey("register-key")
	challenge := challengeFor("register-challenge")
	nestID := "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}

	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		Challenge: challenge,
		PublicKey: key,
		NestID:    nestID,
		CreatedAt: authTestNow,
		ExpiresAt: authTestNow.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}

	user, err := st.RegisterUser(ctx, NewUser{
		ID:          userID,
		PublicKey:   key,
		Username:    "ada",
		DisplayName: "Ada",
		Challenge:   challenge,
		NestID:      nestID,
		Now:         authTestNow,
	})
	if err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}
	if user.ID != userID || user.Username != "ada" {
		t.Fatalf("user = %+v", user)
	}
	if !user.IsOwner {
		t.Fatal("first user is not the nest owner")
	}

	// The challenge is gone even though the account now exists.
	used, err := st.ConsumeAuthChallenge(ctx, challenge, key, nestID, authTestNow)
	if err != nil {
		t.Fatalf("ConsumeAuthChallenge: %v", err)
	}
	if used {
		t.Fatal("registration left the challenge usable")
	}

	// A second registration with a fresh challenge is rejected by key.
	fresh := challengeFor("register-fresh")
	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		Challenge: fresh,
		PublicKey: key,
		NestID:    nestID,
		CreatedAt: authTestNow,
		ExpiresAt: authTestNow.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	_, err = st.RegisterUser(ctx, NewUser{
		ID:        userID + "X",
		PublicKey: key,
		Username:  "grace",
		Challenge: fresh,
		NestID:    nestID,
		Now:       authTestNow,
	})
	if !errors.Is(err, ErrPublicKeyRegistered) {
		t.Fatalf("duplicate key error = %v, want ErrPublicKeyRegistered", err)
	}

	// The failed attempt must not consume the challenge.
	otherChance := challengeFor("register-username")
	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		Challenge: otherChance,
		PublicKey: testPublicKey("grace-key"),
		NestID:    nestID,
		CreatedAt: authTestNow,
		ExpiresAt: authTestNow.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	otherID, err := id.New("usr")
	if err != nil {
		t.Fatalf("other id: %v", err)
	}
	_, err = st.RegisterUser(ctx, NewUser{
		ID:        otherID,
		PublicKey: testPublicKey("grace-key"),
		Username:  "ada",
		Challenge: otherChance,
		NestID:    nestID,
		Now:       authTestNow,
	})
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate username error = %v, want ErrUsernameTaken", err)
	}
}

func TestRegisterUserRejectsExpiredChallenge(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	key := testPublicKey("expired-register-key")
	challenge := challengeFor("expired-register")
	nestID := "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"

	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		Challenge: challenge,
		PublicKey: key,
		NestID:    nestID,
		CreatedAt: authTestNow.Add(-2 * time.Minute),
		ExpiresAt: authTestNow.Add(-time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	_, err = st.RegisterUser(ctx, NewUser{
		ID:        userID,
		PublicKey: key,
		Username:  "late",
		Challenge: challenge,
		NestID:    nestID,
		Now:       authTestNow,
	})
	if !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("error = %v, want ErrChallengeExpired", err)
	}
}

func TestRefreshRotationAndReuse(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := registerTestUser(t, st, testPublicKey("rotate-key"), "rotate")
	familyID := "fam_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	oldHash := []byte("old-hash")
	createTestSession(t, st, user, familyID, "rtk_01ARZ3NDEKTSV4RRFFQ69G5FAV", oldHash, authTestNow.Add(24*time.Hour))

	rotation, err := st.RotateRefreshToken(ctx, RotateRefreshTokenParams{
		OldHash:      oldHash,
		NewID:        "rtk_01ARZ3NDEKTSV4RRFFQ69G5FAW",
		NewHash:      []byte("new-hash"),
		NewExpiresAt: authTestNow.Add(48 * time.Hour),
		Now:          authTestNow,
	})
	if err != nil {
		t.Fatalf("RotateRefreshToken: %v", err)
	}
	if rotation.User.ID != user.ID || rotation.FamilyID != familyID {
		t.Fatalf("rotation = %+v", rotation)
	}

	// The rotated-away token is now a reuse attempt and revokes the family.
	_, err = st.RotateRefreshToken(ctx, RotateRefreshTokenParams{
		OldHash:      oldHash,
		NewID:        "rtk_01ARZ3NDEKTSV4RRFFQ69G5FAX",
		NewHash:      []byte("third-hash"),
		NewExpiresAt: authTestNow.Add(48 * time.Hour),
		Now:          authTestNow.Add(time.Minute),
	})
	if !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("reuse error = %v, want ErrTokenRevoked", err)
	}

	// The whole family is dead, including the newest token.
	_, err = st.AuthPrincipal(ctx, user.ID, familyID, authTestNow)
	if !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("principal error = %v, want ErrTokenRevoked", err)
	}
	_, err = st.RotateRefreshToken(ctx, RotateRefreshTokenParams{
		OldHash:      []byte("new-hash"),
		NewID:        "rtk_01ARZ3NDEKTSV4RRFFQ69G5FAY",
		NewHash:      []byte("fourth-hash"),
		NewExpiresAt: authTestNow.Add(48 * time.Hour),
		Now:          authTestNow.Add(time.Minute),
	})
	if !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("revoked family rotate error = %v, want ErrTokenRevoked", err)
	}
}

func TestRefreshExpiryAndLogout(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := registerTestUser(t, st, testPublicKey("logout-key"), "logout")
	familyID := "fam_01ARZ3NDEKTSV4RRFFQ69G5FB0"
	hash := []byte("logout-hash")
	createTestSession(t, st, user, familyID, "rtk_01ARZ3NDEKTSV4RRFFQ69G5FB0", hash, authTestNow.Add(-time.Minute))

	_, err := st.RotateRefreshToken(ctx, RotateRefreshTokenParams{
		OldHash:      hash,
		NewID:        "rtk_01ARZ3NDEKTSV4RRFFQ69G5FB1",
		NewHash:      []byte("replacement-hash"),
		NewExpiresAt: authTestNow.Add(time.Hour),
		Now:          authTestNow,
	})
	if !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expired rotate error = %v, want ErrTokenExpired", err)
	}

	if err := st.RevokeRefreshToken(ctx, hash, authTestNow); err != nil {
		t.Fatalf("RevokeRefreshToken: %v", err)
	}
	if err := st.RevokeRefreshToken(ctx, hash, authTestNow); err != nil {
		t.Fatalf("second RevokeRefreshToken: %v", err)
	}
	if err := st.RevokeRefreshToken(ctx, []byte("unknown"), authTestNow); err != nil {
		t.Fatalf("unknown RevokeRefreshToken: %v", err)
	}
}

func TestAuthPrincipalRejectsBannedUser(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := registerTestUser(t, st, testPublicKey("ban-key"), "banned")
	familyID := "fam_01ARZ3NDEKTSV4RRFFQ69G5FC0"
	createTestSession(t, st, user, familyID, "rtk_01ARZ3NDEKTSV4RRFFQ69G5FC0", []byte("ban-hash"), authTestNow.Add(time.Hour))

	if _, err := st.AuthPrincipal(ctx, user.ID, familyID, authTestNow); err != nil {
		t.Fatalf("AuthPrincipal before ban: %v", err)
	}

	bannedUntil := protocol.FormatTimestamp(authTestNow.Add(24 * time.Hour))
	if _, err := st.db.ExecContext(ctx,
		`UPDATE users SET banned_until = ? WHERE id = ?`,
		bannedUntil, user.ID,
	); err != nil {
		t.Fatalf("set ban: %v", err)
	}

	if _, err := st.AuthPrincipal(ctx, user.ID, familyID, authTestNow); !errors.Is(err, ErrBanned) {
		t.Fatalf("AuthPrincipal error = %v, want ErrBanned", err)
	}
	_, err := st.RotateRefreshToken(ctx, RotateRefreshTokenParams{
		OldHash:      []byte("ban-hash"),
		NewID:        "rtk_01ARZ3NDEKTSV4RRFFQ69G5FC1",
		NewHash:      []byte("ban-hash-2"),
		NewExpiresAt: authTestNow.Add(2 * time.Hour),
		Now:          authTestNow,
	})
	if !errors.Is(err, ErrBanned) {
		t.Fatalf("banned rotate error = %v, want ErrBanned", err)
	}
}

func TestAuthAuditStorage(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	if err := st.InsertAuthAudit(ctx, AuthAudit{
		Event:     "register",
		Outcome:   "success",
		UserID:    "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		RequestID: "req-1",
		Detail:    "open",
		CreatedAt: authTestNow,
	}); err != nil {
		t.Fatalf("InsertAuthAudit: %v", err)
	}

	var event, outcome, userID, requestID, detail, createdAt string
	if err := st.db.QueryRowContext(ctx, `
		SELECT event, outcome, user_id, request_id, detail, created_at
		FROM auth_audit LIMIT 1
	`).Scan(&event, &outcome, &userID, &requestID, &detail, &createdAt); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if event != "register" || outcome != "success" || detail != "open" {
		t.Fatalf("audit row = %s %s %s", event, outcome, detail)
	}
	if createdAt != protocol.FormatTimestamp(authTestNow) {
		t.Fatalf("created_at = %q", createdAt)
	}
}

func TestCountUsers(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	count, err := st.CountUsers(ctx)
	if err != nil || count != 0 {
		t.Fatalf("initial count = %d, %v", count, err)
	}
	registerTestUser(t, st, testPublicKey("count-key"), "counter")
	count, err = st.CountUsers(ctx)
	if err != nil || count != 1 {
		t.Fatalf("count = %d, %v", count, err)
	}
}

func TestOnlyFirstUserIsOwner(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	first := registerTestUser(t, st, testPublicKey("owner-one"), "ownerone")
	second := registerTestUser(t, st, testPublicKey("owner-two"), "ownertwo")

	if !first.IsOwner {
		t.Fatal("first user is not the owner")
	}
	if second.IsOwner {
		t.Fatal("second user also has the owner flag")
	}

	loadedFirst, err := st.UserByID(ctx, first.ID)
	if err != nil {
		t.Fatalf("UserByID first: %v", err)
	}
	loadedSecond, err := st.UserByID(ctx, second.ID)
	if err != nil {
		t.Fatalf("UserByID second: %v", err)
	}
	if !loadedFirst.IsOwner || loadedSecond.IsOwner {
		t.Fatalf("persisted owner flags = %v/%v", loadedFirst.IsOwner, loadedSecond.IsOwner)
	}
}
