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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/attachments"
	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/gateway"
	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/invite"
	"github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/media"
	"github.com/huginn/huginn-nest/internal/nestkey"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/retention"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/internal/version"
	"github.com/huginn/huginn-nest/migrations"
)

type authTestClock struct {
	now time.Time
}

func (c *authTestClock) Now() time.Time { return c.now }

type authTestEnv struct {
	app       *fiber.App
	store     *store.Store
	clock     *authTestClock
	private   ed25519.PrivateKey
	public    string
	nestID    string
	gateway   *gateway.Hub
	retention *retentionSpy
	media     *media.Service
	lua       *recordingLua
}

type recordingLua struct {
	mu       sync.Mutex
	enabled  bool
	messages []lua.MessageEvent
	members  []lua.MemberEvent
	voices   []string
}

func (r *recordingLua) Enabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enabled
}

func (r *recordingLua) NotifyMessage(event lua.MessageEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, event)
}

func (r *recordingLua) NotifyMemberJoin(event lua.MemberEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members = append(r.members, event)
}

func (r *recordingLua) NotifyMemberLeave(event lua.MemberEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members = append(r.members, event)
}

func (r *recordingLua) NotifyVoice(channelID string, _ any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.voices = append(r.voices, channelID)
}

func newAuthTestEnv(t *testing.T, open bool) *authTestEnv {
	t.Helper()
	return newAuthTestEnvWithConfig(t, open, nil)
}

func newVoiceTestEnv(t *testing.T, mediaEnabled bool) *authTestEnv {
	t.Helper()
	return newAuthTestEnvWithMedia(t, true, nil, mediaEnabled)
}

func newAuthTestEnvWithConfig(t *testing.T, open bool, mutate func(*auth.Config)) *authTestEnv {
	t.Helper()
	return newAuthTestEnvWithMedia(t, open, mutate, true)
}

func newAuthTestEnvWithMedia(t *testing.T, open bool, mutate func(*auth.Config), mediaEnabled bool) *authTestEnv {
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
	authConfig := auth.Config{
		NestID:           nestID,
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
		mutate(&authConfig)
	}
	service, err := auth.New(authConfig)
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}

	// The nest identity itself does not matter here; the user key is separate.
	_, userPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	community := domain.NewCommunity(st, clock.Now)
	members := domain.NewMembers(st, clock.Now)
	roles := domain.NewRoles(st, clock.Now, slog.New(slog.NewTextHandler(io.Discard, nil)))
	permResolver := permissions.NewResolver(st)
	attachmentStorage, err := attachments.NewStorage(filepath.Join(t.TempDir(), "attachments"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	attachmentService := attachments.NewService(st, attachmentStorage, clock.Now)

	gatewayHub, err := gateway.New(gateway.Config{
		Version:           version.GatewayVersion,
		HeartbeatInterval: 30 * time.Second,
		HeartbeatTimeout:  10 * time.Second,
		IdentifyTimeout:   10 * time.Second,
		ResumeWindow:      5 * time.Minute,
		MaxPayloadBytes:   1 << 20,
		Auth:              service,
		ChannelAuthorizer: permResolver,
		MemberLoader: func(ctx context.Context, userID string) (any, error) {
			member, err := members.Get(ctx, userID)
			if err != nil {
				return nil, err
			}
			return MemberPayload(member), nil
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = gatewayHub.Shutdown(ctx)
		cancel()
	})

	retentionService := &retentionSpy{Worker: retention.NewWorker(st, gatewayHub, slog.New(slog.NewTextHandler(io.Discard, nil)))}

	mediaConfig := media.DefaultConfig()
	mediaConfig.Enabled = mediaEnabled
	mediaConfig.Channels = st
	mediaConfig.Authorizer = permResolver
	mediaConfig.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	mediaConfig.Now = clock.Now
	mediaService, err := media.New(mediaConfig)
	if err != nil {
		t.Fatalf("media.New: %v", err)
	}
	mediaService.SetPublisher(gatewayHub)
	t.Cleanup(func() {
		mediaService.Shutdown(context.Background())
	})
	luaNotifier := &recordingLua{enabled: true}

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
		Profiles:     st,
		Metadata:     st,
		Auth:         service,
		Community:    community,
		Members:      members,
		Roles:        roles,
		Permissions:  permResolver,
		Attachments:  attachmentService,
		Retention:    retentionService,
		Gateway:      gatewayHub,
		Media:        mediaService,
		Lua:          luaNotifier,
		ReadyTimeout: time.Second,
	})

	return &authTestEnv{
		app:       app,
		store:     st,
		clock:     clock,
		private:   userPrivate,
		public:    base64.RawURLEncoding.EncodeToString(userPrivate.Public().(ed25519.PublicKey)),
		nestID:    nestID,
		gateway:   gatewayHub,
		retention: retentionService,
		media:     mediaService,
		lua:       luaNotifier,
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

func TestAuthInviteRegistrationHTTP(t *testing.T) {
	env := newAuthTestEnvWithConfig(t, false, func(cfg *auth.Config) {
		cfg.InviteRequired = true
	})

	challenge := env.challenge(t, env.public)
	resp := postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key": env.public,
		"challenge":  challenge.Challenge,
		"signature":  env.sign(challenge.Challenge),
		"username":   "ada",
	})
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("missing invite status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "registration_closed" {
		t.Fatalf("missing invite code = %q", body.Error.Code)
	}
	details, _ := body.Error.Details.(map[string]any)
	if details["invite_required"] != true {
		t.Fatalf("missing invite details = %#v", body.Error.Details)
	}

	inviteID, err := id.New("inv")
	if err != nil {
		t.Fatalf("invite id: %v", err)
	}
	if err := env.store.CreateInvite(context.Background(), store.Invite{
		ID:        inviteID,
		CreatedAt: env.clock.now,
		MaxUses:   1,
	}, invite.Hash("http-invite-code")); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	challenge = env.challenge(t, env.public)
	resp = postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key":  env.public,
		"challenge":   challenge.Challenge,
		"signature":   env.sign(challenge.Challenge),
		"username":    "ada",
		"invite_code": "http-invite-code",
	})
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("invite register status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}

	challenge = env.challenge(t, env.public)
	resp = postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key":  env.public,
		"challenge":   challenge.Challenge,
		"signature":   env.sign(challenge.Challenge),
		"username":    "ada2",
		"invite_code": "http-invite-code",
	})
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("reused invite status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_invite" {
		t.Fatalf("reused invite code = %q", body.Error.Code)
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

func getWithBearer(t *testing.T, app *fiber.App, path, token string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})
	return resp
}

func TestCurrentUserHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	resp := getWithBearer(t, env.app, "/api/v1/users/@me", pair.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("cache-control = %q", got)
	}
	profile := decodeBody[userProfileResponse](t, resp)
	if profile.ID != pair.User.ID || profile.Username != "ada" || profile.DisplayName != "Test User" {
		t.Fatalf("profile = %+v", profile)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", profile.CreatedAt); err != nil {
		t.Errorf("created_at = %q: %v", profile.CreatedAt, err)
	}
}

func TestCurrentUserRequiresBearer(t *testing.T) {
	env := newAuthTestEnv(t, true)

	for _, tt := range []struct {
		name   string
		header string
	}{
		{name: "missing", header: ""},
		{name: "wrong scheme", header: "Basic abc"},
		{name: "empty bearer", header: "Bearer "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/v1/users/@me", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			resp, err := env.app.Test(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() {
				_ = resp.Body.Close()
			}()
			if resp.StatusCode != fiber.StatusUnauthorized {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			body := decodeBody[errorEnvelope](t, resp)
			if body.Error.Code != "unauthorized" {
				t.Errorf("error code = %q", body.Error.Code)
			}
		})
	}
}

func TestAuthRefreshAndReuseHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	resp := postJSON(t, env.app, "/api/v1/auth/refresh", map[string]string{"refresh_token": pair.RefreshToken})
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("refresh status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	rotated := decodeBody[tokenPairResponse](t, resp)
	if rotated.RefreshToken == pair.RefreshToken {
		t.Fatal("refresh token did not rotate")
	}
	if got := getWithBearer(t, env.app, "/api/v1/users/@me", rotated.AccessToken); got.StatusCode != fiber.StatusOK {
		t.Fatalf("rotated access status = %d", got.StatusCode)
	}
	if got := getWithBearer(t, env.app, "/api/v1/users/@me", pair.AccessToken); got.StatusCode != fiber.StatusOK {
		t.Fatalf("original access before reuse status = %d", got.StatusCode)
	}

	// Reusing the old token revokes the family.
	resp = postJSON(t, env.app, "/api/v1/auth/refresh", map[string]string{"refresh_token": pair.RefreshToken})
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("reuse status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "token_revoked" {
		t.Errorf("reuse error code = %q", body.Error.Code)
	}

	resp = getWithBearer(t, env.app, "/api/v1/users/@me", rotated.AccessToken)
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("family access status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "token_revoked" {
		t.Errorf("family access error code = %q", body.Error.Code)
	}

	resp = getWithBearer(t, env.app, "/api/v1/users/@me", pair.AccessToken)
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("original access after reuse status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "token_revoked" {
		t.Errorf("original access error code = %q", body.Error.Code)
	}
}

func TestAuthLogoutHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	resp := postJSON(t, env.app, "/api/v1/auth/logout", map[string]string{"refresh_token": pair.RefreshToken})
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("logout status = %d", resp.StatusCode)
	}
	resp = postJSON(t, env.app, "/api/v1/auth/logout", map[string]string{"refresh_token": pair.RefreshToken})
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("second logout status = %d", resp.StatusCode)
	}
	resp = postJSON(t, env.app, "/api/v1/auth/logout", map[string]string{"refresh_token": strings.Repeat("a", 43)})
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("unknown logout status = %d", resp.StatusCode)
	}

	resp = postJSON(t, env.app, "/api/v1/auth/refresh", map[string]string{"refresh_token": pair.RefreshToken})
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("refresh after logout status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "token_revoked" {
		t.Errorf("refresh after logout code = %q", body.Error.Code)
	}

	resp = postJSON(t, env.app, "/api/v1/auth/logout", map[string]string{"refresh_token": "short"})
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("short token status = %d", resp.StatusCode)
	}
}

func TestAuthExpiredAccessHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")
	env.clock.now = env.clock.now.Add(16 * time.Minute)

	resp := getWithBearer(t, env.app, "/api/v1/users/@me", pair.AccessToken)
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "token_expired" {
		t.Errorf("error code = %q", body.Error.Code)
	}
}

func TestAuthBannedHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")
	until := env.clock.now.Add(24 * time.Hour)
	if err := env.store.SetUserBannedUntil(context.Background(), pair.User.ID, &until, env.clock.now); err != nil {
		t.Fatalf("SetUserBannedUntil: %v", err)
	}

	resp := getWithBearer(t, env.app, "/api/v1/users/@me", pair.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("me status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "forbidden" {
		t.Errorf("me error code = %q", body.Error.Code)
	}

	resp = postJSON(t, env.app, "/api/v1/auth/refresh", map[string]string{"refresh_token": pair.RefreshToken})
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("refresh status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "forbidden" {
		t.Errorf("refresh error code = %q", body.Error.Code)
	}
}

func TestAuthRateLimitHTTP(t *testing.T) {
	env := newAuthTestEnvWithConfig(t, true, func(cfg *auth.Config) {
		cfg.RateLimitPerMinute = 2
	})

	for i := 0; i < 2; i++ {
		resp := postJSON(t, env.app, "/api/v1/auth/challenge", map[string]string{"public_key": env.public})
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("challenge %d status = %d", i, resp.StatusCode)
		}
	}

	resp := postJSON(t, env.app, "/api/v1/auth/challenge", map[string]string{"public_key": env.public})
	if resp.StatusCode != fiber.StatusTooManyRequests {
		t.Fatalf("rate limit status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Retry-After"); got == "" {
		t.Error("Retry-After is missing")
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("cache-control = %q", got)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "rate_limited" {
		t.Errorf("error code = %q", body.Error.Code)
	}
	details, ok := body.Error.Details.(map[string]any)
	if !ok || details["retry_after"] == nil {
		t.Fatalf("details = %#v", body.Error.Details)
	}
}
