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

package http

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/nestkey"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

type authTestClock struct {
	now time.Time
}

func (c *authTestClock) Now() time.Time { return c.now }

type authTestEnv struct {
	app     *fiber.App
	store   *store.Store
	clock   *authTestClock
	private ed25519.PrivateKey
	public  string
	nestID  string
}

func newAuthTestEnv(t *testing.T, open bool) *authTestEnv {
	t.Helper()
	ctx := context.Background()
	nestID := testNestID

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
	if _, err := st.EnsureNest(ctx, "Test Nest", "A test nest."); err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	key, err := nestkey.LoadOrCreate(filepath.Join(t.TempDir(), "auth_ed25519.key"))
	if err != nil {
		t.Fatalf("LoadOrCreate key: %v", err)
	}

	clock := &authTestClock{now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	service, err := auth.New(auth.Config{
		NestID:           nestID,
		RegistrationOpen: open,
		AccessTokenTTL:   15 * time.Minute,
		RefreshTokenTTL:  30 * 24 * time.Hour,
		ChallengeTTL:     time.Minute,
		Key:              key,
		Store:            st,
		Now:              clock.Now,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}

	// The nest identity itself does not matter here; the user key is separate.
	_, userPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	app := New(Options{
		NestID:       nestID,
		Name:         "Test Nest",
		Description:  "A test nest.",
		PublicURL:    "https://nest.example.test",
		PublicKey:    "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo",
		Version:      "test-version",
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:        st,
		Users:        st,
		Auth:         service,
		ReadyTimeout: time.Second,
	})

	return &authTestEnv{
		app:     app,
		store:   st,
		clock:   clock,
		private: userPrivate,
		public:  base64.RawURLEncoding.EncodeToString(userPrivate.Public().(ed25519.PublicKey)),
		nestID:  nestID,
	}
}

func (e *authTestEnv) sign(challenge string) string {
	signature := ed25519.Sign(e.private, []byte("HUGINN-AUTH-V1\n"+e.nestID+"\n"+challenge))
	return base64.RawURLEncoding.EncodeToString(signature)
}

func postJSON(t *testing.T, app *fiber.App, path string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest("POST", path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})
	return resp
}

func decodeBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var value T
	if err := json.NewDecoder(resp.Body).Decode(&value); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return value
}

func (e *authTestEnv) challenge(t *testing.T, publicKey string) challengeResponse {
	t.Helper()
	resp := postJSON(t, e.app, "/api/v1/auth/challenge", map[string]string{"public_key": publicKey})
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("challenge status = %d", resp.StatusCode)
	}
	return decodeBody[challengeResponse](t, resp)
}

func (e *authTestEnv) register(t *testing.T, username string) tokenPairResponse {
	t.Helper()
	challenge := e.challenge(t, e.public)
	resp := postJSON(t, e.app, "/api/v1/auth/register", map[string]string{
		"public_key":   e.public,
		"challenge":    challenge.Challenge,
		"signature":    e.sign(challenge.Challenge),
		"username":     username,
		"display_name": "Test User",
	})
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("register status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	return decodeBody[tokenPairResponse](t, resp)
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(raw)
}

func TestAuthChallengeHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)

	resp := postJSON(t, env.app, "/api/v1/auth/challenge", map[string]string{"public_key": env.public})
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("cache-control = %q", got)
	}
	if got := resp.Header.Get("Huginn-Spec-Version"); got == "" {
		t.Error("Huginn-Spec-Version is missing")
	}

	body := decodeBody[challengeResponse](t, resp)
	if body.NestID != testNestID {
		t.Errorf("nest_id = %q", body.NestID)
	}
	if len(body.Challenge) != 43 {
		t.Errorf("challenge length = %d", len(body.Challenge))
	}
	expires, err := time.Parse("2006-01-02T15:04:05.000Z", body.ExpiresAt)
	if err != nil {
		t.Fatalf("expires_at %q: %v", body.ExpiresAt, err)
	}
	if want := env.clock.now.Add(time.Minute); !expires.Equal(want) {
		t.Errorf("expires_at = %s, want %s", expires, want)
	}
}

func TestAuthRegisterAndVerifyHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	if pair.TokenType != "Bearer" || pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatalf("token pair = %+v", pair)
	}
	if pair.User.ID == "" || pair.User.DisplayName != "Test User" {
		t.Fatalf("user summary = %+v", pair.User)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", pair.User.CreatedAt); err != nil {
		t.Errorf("created_at = %q: %v", pair.User.CreatedAt, err)
	}

	challenge := env.challenge(t, env.public)
	resp := postJSON(t, env.app, "/api/v1/auth/verify", map[string]string{
		"public_key": env.public,
		"challenge":  challenge.Challenge,
		"signature":  env.sign(challenge.Challenge),
	})
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("verify status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	verifyPair := decodeBody[tokenPairResponse](t, resp)
	if verifyPair.User.ID != pair.User.ID {
		t.Errorf("verify user = %q, want %q", verifyPair.User.ID, pair.User.ID)
	}
}

func TestAuthRegisterReplayAndDuplicate(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	// A fresh challenge reaches the key-conflict check.
	challenge := env.challenge(t, env.public)
	signature := env.sign(challenge.Challenge)
	resp := postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key": env.public,
		"challenge":  challenge.Challenge,
		"signature":  signature,
		"username":   "grace",
	})
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "already_registered" {
		t.Errorf("error code = %q", body.Error.Code)
	}

	// A failed registration rolls the challenge back, so a retry reports the
	// same key conflict rather than a challenge error.
	resp = postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key": env.public,
		"challenge":  challenge.Challenge,
		"signature":  signature,
		"username":   "grace",
	})
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("retry status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "already_registered" {
		t.Errorf("retry error code = %q", body.Error.Code)
	}

	// A successful verification consumes a challenge, so its replay fails.
	verifyChallenge := env.challenge(t, env.public)
	verifySignature := env.sign(verifyChallenge.Challenge)
	resp = postJSON(t, env.app, "/api/v1/auth/verify", map[string]string{
		"public_key": env.public,
		"challenge":  verifyChallenge.Challenge,
		"signature":  verifySignature,
	})
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("verify status = %d", resp.StatusCode)
	}
	resp = postJSON(t, env.app, "/api/v1/auth/verify", map[string]string{
		"public_key": env.public,
		"challenge":  verifyChallenge.Challenge,
		"signature":  verifySignature,
	})
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("verify replay status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "challenge_expired" {
		t.Errorf("verify replay error code = %q", body.Error.Code)
	}
	if pair.User.ID == "" {
		t.Fatal("first registration did not return a user")
	}
}

func TestAuthInvalidSignatureHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	challenge := env.challenge(t, env.public)

	resp := postJSON(t, env.app, "/api/v1/auth/verify", map[string]string{
		"public_key": env.public,
		"challenge":  challenge.Challenge,
		"signature":  base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)),
	})
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_signature" {
		t.Errorf("error code = %q", body.Error.Code)
	}
	if body.Error.RequestID == "" || body.Error.RequestID != resp.Header.Get("X-Request-ID") {
		t.Errorf("request id = %q, header = %q", body.Error.RequestID, resp.Header.Get("X-Request-ID"))
	}
	if body.Error.Details != nil {
		t.Errorf("details = %#v, want null", body.Error.Details)
	}
}

func TestAuthRegistrationClosedHTTP(t *testing.T) {
	env := newAuthTestEnv(t, false)
	challenge := env.challenge(t, env.public)

	resp := postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key": env.public,
		"challenge":  challenge.Challenge,
		"signature":  env.sign(challenge.Challenge),
		"username":   "ada",
	})
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "registration_closed" {
		t.Errorf("error code = %q", body.Error.Code)
	}
}

func TestAuthRequiresJSON(t *testing.T) {
	env := newAuthTestEnv(t, true)

	req := httptest.NewRequest("POST", "/api/v1/auth/challenge", bytes.NewReader([]byte(`{"public_key":"x"}`)))
	resp, err := env.app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != fiber.StatusUnsupportedMediaType {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "unsupported_media_type" {
		t.Errorf("error code = %q", body.Error.Code)
	}
}

func TestAuthMalformedJSON(t *testing.T) {
	env := newAuthTestEnv(t, true)

	req := httptest.NewRequest("POST", "/api/v1/auth/challenge", bytes.NewReader([]byte(`{`)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_request" {
		t.Errorf("error code = %q", body.Error.Code)
	}
}
