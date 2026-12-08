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
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/nestkey"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

var testNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time { return c.now }

type testEnv struct {
	service *Service
	store   *store.Store
	clock   *testClock
	private ed25519.PrivateKey
	public  string
}

func newTestEnv(t *testing.T, open bool, mutate func(*Config)) *testEnv {
	t.Helper()
	ctx := context.Background()

	st, err := store.Open(ctx, store.Options{
		Path:        filepath.Join(t.TempDir(), "nest.db"),
		BusyTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close store: %v", err)
		}
	})
	if _, err := st.Migrate(ctx, migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	key, err := nestkey.LoadOrCreate(filepath.Join(t.TempDir(), "auth_ed25519.key"))
	if err != nil {
		t.Fatalf("LoadOrCreate key: %v", err)
	}
	clock := &testClock{now: testNow}
	cfg := Config{
		NestID:           "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		RegistrationOpen: open,
		AccessTokenTTL:   15 * time.Minute,
		RefreshTokenTTL:  30 * 24 * time.Hour,
		ChallengeTTL:     time.Minute,
		Key:              key,
		Store:            st,
		Now:              clock.Now,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	service, err := New(cfg)
	if err != nil {
		t.Fatalf("New service: %v", err)
	}

	// In real life the user holds this key; the test only needs its public half.
	userPrivate := ed25519.NewKeyFromSeed(bytesOf(1))
	return &testEnv{
		service: service,
		store:   st,
		clock:   clock,
		private: userPrivate,
		public:  base64.RawURLEncoding.EncodeToString(userPrivate.Public().(ed25519.PublicKey)),
	}
}

func bytesOf(value byte) []byte {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = value
	}
	return seed
}

func (e *testEnv) challenge(t *testing.T, public string) Challenge {
	t.Helper()
	result, err := e.service.Challenge(context.Background(), public, "192.0.2.10", "req-challenge")
	if err != nil {
		t.Fatalf("Challenge: %v", err)
	}
	return result
}

func (e *testEnv) sign(t *testing.T, challenge string) string {
	t.Helper()
	signature := ed25519.Sign(e.private, canonicalAuthBytes(e.service.nestID, challenge))
	return base64.RawURLEncoding.EncodeToString(signature)
}

func (e *testEnv) register(t *testing.T, public, username string) TokenPair {
	t.Helper()
	result := e.challenge(t, public)
	pair, err := e.service.Register(context.Background(), RegisterInput{
		PublicKey:   public,
		Challenge:   result.Challenge,
		Signature:   e.sign(t, result.Challenge),
		Username:    username,
		DisplayName: "Test User",
	}, "192.0.2.10", "req-test")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	return pair
}

func TestRegisterAndAuthenticate(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")

	if pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("token pair is missing a token")
	}
	if pair.AccessExpiresAt != testNow.Add(15*time.Minute) {
		t.Errorf("access_expires_at = %s", pair.AccessExpiresAt)
	}
	if pair.RefreshExpiresAt != testNow.Add(30*24*time.Hour) {
		t.Errorf("refresh_expires_at = %s", pair.RefreshExpiresAt)
	}
	if pair.User.DisplayName != "Test User" {
		t.Errorf("display_name = %q", pair.User.DisplayName)
	}

	principal, err := env.service.Authenticate(context.Background(), "Bearer "+pair.AccessToken, "req-auth")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if principal.User.ID != pair.User.ID || principal.User.Username != "ada" {
		t.Errorf("principal = %+v", principal.User)
	}
	if principal.FamilyID == "" {
		t.Error("family id is empty")
	}
}

func TestRegisterIsOncePerKey(t *testing.T) {
	env := newTestEnv(t, true, nil)
	env.register(t, env.public, "ada")

	result := env.challenge(t, env.public)
	_, err := env.service.Register(context.Background(), RegisterInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: env.sign(t, result.Challenge),
		Username:  "grace",
	}, "192.0.2.10", "req-2")
	if !IsCode(err, "already_registered") {
		t.Fatalf("error = %v, want already_registered", err)
	}
}

func TestRegisterRejectsTakenUsername(t *testing.T) {
	env := newTestEnv(t, true, nil)
	otherPrivate := ed25519.NewKeyFromSeed(bytesOf(2))
	otherPublic := base64.RawURLEncoding.EncodeToString(otherPrivate.Public().(ed25519.PublicKey))

	env.register(t, env.public, "ada")
	result := env.challenge(t, otherPublic)
	signature := ed25519.Sign(otherPrivate, canonicalAuthBytes(env.service.nestID, result.Challenge))
	_, err := env.service.Register(context.Background(), RegisterInput{
		PublicKey: otherPublic,
		Challenge: result.Challenge,
		Signature: base64.RawURLEncoding.EncodeToString(signature),
		Username:  "ADA",
	}, "192.0.2.10", "req-2")
	if !IsCode(err, "username_taken") {
		t.Fatalf("error = %v, want username_taken", err)
	}
}

func TestVerifyAndChallengeReplay(t *testing.T) {
	env := newTestEnv(t, true, nil)
	env.register(t, env.public, "ada")

	result := env.challenge(t, env.public)
	pair, err := env.service.Verify(context.Background(), VerifyInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: env.sign(t, result.Challenge),
	}, "192.0.2.10", "req-verify")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if pair.AccessToken == "" {
		t.Fatal("verify did not issue an access token")
	}

	_, err = env.service.Verify(context.Background(), VerifyInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: env.sign(t, result.Challenge),
	}, "192.0.2.10", "req-replay")
	if !IsCode(err, "challenge_expired") {
		t.Fatalf("replay error = %v, want challenge_expired", err)
	}
}

func TestVerifyUnknownKey(t *testing.T) {
	env := newTestEnv(t, true, nil)
	otherPrivate := ed25519.NewKeyFromSeed(bytesOf(3))
	otherPublic := base64.RawURLEncoding.EncodeToString(otherPrivate.Public().(ed25519.PublicKey))

	result := env.challenge(t, otherPublic)
	signature := ed25519.Sign(otherPrivate, canonicalAuthBytes(env.service.nestID, result.Challenge))
	_, err := env.service.Verify(context.Background(), VerifyInput{
		PublicKey: otherPublic,
		Challenge: result.Challenge,
		Signature: base64.RawURLEncoding.EncodeToString(signature),
	}, "192.0.2.10", "req-unknown")
	if !IsCode(err, "not_registered") {
		t.Fatalf("error = %v, want not_registered", err)
	}
}

func TestChallengeExpiry(t *testing.T) {
	env := newTestEnv(t, true, nil)
	env.register(t, env.public, "ada")

	result := env.challenge(t, env.public)
	signature := env.sign(t, result.Challenge)
	env.clock.now = env.clock.now.Add(61 * time.Second)

	_, err := env.service.Verify(context.Background(), VerifyInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: signature,
	}, "192.0.2.10", "req-expired")
	if !IsCode(err, "challenge_expired") {
		t.Fatalf("error = %v, want challenge_expired", err)
	}
}

func TestInvalidSignatureAndInput(t *testing.T) {
	env := newTestEnv(t, true, nil)
	env.register(t, env.public, "ada")
	result := env.challenge(t, env.public)

	_, err := env.service.Verify(context.Background(), VerifyInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)),
	}, "192.0.2.10", "req-bad-sig")
	if !IsCode(err, "invalid_signature") {
		t.Fatalf("bad signature error = %v", err)
	}

	_, err = env.service.Challenge(context.Background(), "not-a-key", "192.0.2.11", "req-bad-key")
	if !IsCode(err, "invalid_request") {
		t.Fatalf("bad key error = %v", err)
	}
}

func TestChallengeIsBoundToKey(t *testing.T) {
	env := newTestEnv(t, true, nil)
	env.register(t, env.public, "ada")

	otherPrivate := ed25519.NewKeyFromSeed(bytesOf(4))
	otherPublic := base64.RawURLEncoding.EncodeToString(otherPrivate.Public().(ed25519.PublicKey))
	result := env.challenge(t, env.public)

	signature := ed25519.Sign(otherPrivate, canonicalAuthBytes(env.service.nestID, result.Challenge))
	_, err := env.service.Verify(context.Background(), VerifyInput{
		PublicKey: otherPublic,
		Challenge: result.Challenge,
		Signature: base64.RawURLEncoding.EncodeToString(signature),
	}, "192.0.2.10", "req-wrong-key")
	if !IsCode(err, "challenge_expired") {
		t.Fatalf("error = %v, want challenge_expired", err)
	}
}

func TestRegistrationClosed(t *testing.T) {
	env := newTestEnv(t, false, nil)
	result := env.challenge(t, env.public)

	_, err := env.service.Register(context.Background(), RegisterInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: env.sign(t, result.Challenge),
		Username:  "ada",
	}, "192.0.2.10", "req-closed")
	if !IsCode(err, "registration_closed") {
		t.Fatalf("error = %v, want registration_closed", err)
	}
	var authErr *Error
	if ok := errors.As(err, &authErr); !ok {
		t.Fatalf("error is not *Error: %T", err)
	}
	details, ok := authErr.Details.(map[string]any)
	if !ok || details["invite_required"] != true {
		t.Fatalf("details = %#v", authErr.Details)
	}
}

func TestAccessTokenExpiryAndTamper(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")

	env.clock.now = env.clock.now.Add(16 * time.Minute)
	_, err := env.service.Authenticate(context.Background(), "Bearer "+pair.AccessToken, "req-expired")
	if !IsCode(err, "token_expired") {
		t.Fatalf("expired token error = %v", err)
	}

	env.clock.now = testNow
	parts := strings.Split(pair.AccessToken, ".")
	if len(parts) != 3 || parts[1] == "" {
		t.Fatalf("access token is not a JWT: %q", pair.AccessToken)
	}
	parts[1] = "x" + parts[1][1:]
	tampered := strings.Join(parts, ".")
	_, err = env.service.Authenticate(context.Background(), "Bearer "+tampered, "req-tamper")
	if !IsCode(err, "unauthorized") {
		t.Fatalf("tampered token error = %v", err)
	}

	_, err = env.service.Authenticate(context.Background(), "", "req-missing")
	if !IsCode(err, "unauthorized") {
		t.Fatalf("missing token error = %v", err)
	}
}

func TestBannedUserCannotVerify(t *testing.T) {
	env := newTestEnv(t, true, nil)
	env.register(t, env.public, "ada")
	user, err := env.store.UserByPublicKey(context.Background(), env.public)
	if err != nil {
		t.Fatalf("UserByPublicKey: %v", err)
	}
	until := testNow.Add(24 * time.Hour)
	if err := env.store.SetUserBannedUntil(context.Background(), user.ID, &until, testNow); err != nil {
		t.Fatalf("SetUserBannedUntil: %v", err)
	}

	result := env.challenge(t, env.public)
	_, err = env.service.Verify(context.Background(), VerifyInput{
		PublicKey: env.public,
		Challenge: result.Challenge,
		Signature: env.sign(t, result.Challenge),
	}, "192.0.2.10", "req-banned")
	if !IsCode(err, "forbidden") {
		t.Fatalf("error = %v, want forbidden", err)
	}

	registerChallenge := env.challenge(t, env.public)
	_, err = env.service.Register(context.Background(), RegisterInput{
		PublicKey: env.public,
		Challenge: registerChallenge.Challenge,
		Signature: env.sign(t, registerChallenge.Challenge),
		Username:  "banned2",
	}, "192.0.2.10", "req-banned-register")
	if !IsCode(err, "forbidden") {
		t.Fatalf("register error = %v, want forbidden", err)
	}
}

func TestRefreshRotatesAndReuseRevokesFamily(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")

	rotated, err := env.service.Refresh(context.Background(), pair.RefreshToken, "192.0.2.10", "req-refresh")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rotated.RefreshToken == pair.RefreshToken {
		t.Fatal("refresh token was not rotated")
	}
	if _, err := env.service.Authenticate(context.Background(), "Bearer "+rotated.AccessToken, "req-auth"); err != nil {
		t.Fatalf("rotated access token failed: %v", err)
	}

	_, err = env.service.Refresh(context.Background(), pair.RefreshToken, "192.0.2.10", "req-reuse")
	if !IsCode(err, "token_revoked") {
		t.Fatalf("reuse error = %v, want token_revoked", err)
	}

	// Reuse detection kills the whole family, including the newest pair.
	_, err = env.service.Refresh(context.Background(), rotated.RefreshToken, "192.0.2.10", "req-new-refresh")
	if !IsCode(err, "token_revoked") {
		t.Fatalf("family refresh error = %v, want token_revoked", err)
	}
	_, err = env.service.Authenticate(context.Background(), "Bearer "+rotated.AccessToken, "req-auth-2")
	if !IsCode(err, "token_revoked") {
		t.Fatalf("family access error = %v, want token_revoked", err)
	}
}

func TestRefreshExpiry(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")
	env.clock.now = env.clock.now.Add(31 * 24 * time.Hour)

	_, err := env.service.Refresh(context.Background(), pair.RefreshToken, "192.0.2.10", "req-expired")
	if !IsCode(err, "token_expired") {
		t.Fatalf("error = %v, want token_expired", err)
	}
}

func TestLogoutIsIdempotentAndRevokesFamilyOnReuse(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")

	if err := env.service.Logout(context.Background(), pair.RefreshToken, "192.0.2.10", "req-logout"); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if err := env.service.Logout(context.Background(), pair.RefreshToken, "192.0.2.10", "req-logout-2"); err != nil {
		t.Fatalf("second Logout: %v", err)
	}
	if err := env.service.Logout(context.Background(), strings.Repeat("a", 43), "192.0.2.10", "req-logout-3"); err != nil {
		t.Fatalf("unknown Logout: %v", err)
	}
	if err := env.service.Logout(context.Background(), "short", "192.0.2.10", "req-logout-4"); !IsCode(err, "invalid_request") {
		t.Fatalf("short token error = %v", err)
	}

	_, err := env.service.Refresh(context.Background(), pair.RefreshToken, "192.0.2.10", "req-after-logout")
	if !IsCode(err, "token_revoked") {
		t.Fatalf("refresh after logout error = %v", err)
	}
}

func TestBannedUserCannotAuthenticate(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")
	user, err := env.store.UserByPublicKey(context.Background(), env.public)
	if err != nil {
		t.Fatalf("UserByPublicKey: %v", err)
	}
	until := testNow.Add(24 * time.Hour)
	if err := env.store.SetUserBannedUntil(context.Background(), user.ID, &until, testNow); err != nil {
		t.Fatalf("SetUserBannedUntil: %v", err)
	}

	_, err = env.service.Authenticate(context.Background(), "Bearer "+pair.AccessToken, "req-banned")
	if !IsCode(err, "forbidden") {
		t.Fatalf("access error = %v, want forbidden", err)
	}
	_, err = env.service.Refresh(context.Background(), pair.RefreshToken, "192.0.2.10", "req-banned-refresh")
	if !IsCode(err, "forbidden") {
		t.Fatalf("refresh error = %v, want forbidden", err)
	}
}

func TestCheckSessionIgnoresAccessExpiryButRejectsBan(t *testing.T) {
	env := newTestEnv(t, true, nil)
	pair := env.register(t, env.public, "ada")
	principal, err := env.service.Authenticate(context.Background(), "Bearer "+pair.AccessToken, "req-auth")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}

	env.clock.now = env.clock.now.Add(16 * time.Minute)
	checked, err := env.service.CheckSession(context.Background(), principal.User.ID, principal.FamilyID)
	if err != nil {
		t.Fatalf("CheckSession after access expiry: %v", err)
	}
	if checked.User.ID != principal.User.ID {
		t.Fatalf("checked user = %q", checked.User.ID)
	}

	until := env.clock.now.Add(24 * time.Hour)
	if err := env.store.SetUserBannedUntil(context.Background(), principal.User.ID, &until, env.clock.now); err != nil {
		t.Fatalf("SetUserBannedUntil: %v", err)
	}
	_, err = env.service.CheckSession(context.Background(), principal.User.ID, principal.FamilyID)
	if !IsCode(err, "forbidden") {
		t.Fatalf("banned CheckSession error = %v", err)
	}
}

func TestRateLimit(t *testing.T) {
	env := newTestEnv(t, true, func(cfg *Config) {
		cfg.RateLimitPerMinute = 2
		cfg.RegistrationLimitPerHour = 2
	})

	env.challenge(t, env.public)
	env.challenge(t, env.public)
	_, err := env.service.Challenge(context.Background(), env.public, "192.0.2.10", "req-challenge")
	if !IsCode(err, "rate_limited") {
		t.Fatalf("error = %v, want rate_limited", err)
	}
	var authErr *Error
	if ok := errors.As(err, &authErr); !ok {
		t.Fatalf("error is not *Error: %T", err)
	}
	if authErr.RetryAfter < 1 {
		t.Fatalf("retry_after = %d", authErr.RetryAfter)
	}
}

func TestUsernameValidation(t *testing.T) {
	tests := []string{"", "a", "Ada Lovelace", "-ada", "ada-", strings.Repeat("a", 33), "ádá"}
	for _, username := range tests {
		if _, err := normalizeUsername(username); err == nil {
			t.Errorf("username %q was accepted", username)
		}
	}
	for _, username := range []string{"ada", "ADA", "ada.example", "a_b-c"} {
		if _, err := normalizeUsername(username); err != nil {
			t.Errorf("username %q rejected: %v", username, err)
		}
	}
}
