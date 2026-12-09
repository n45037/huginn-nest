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
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/version"
)

const testNestID = "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"

type pingerFunc func(context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

type userCounterFunc func(context.Context) (int64, error)

func (f userCounterFunc) CountUsers(ctx context.Context) (int64, error) { return f(ctx) }

func newTestAppWithStore(t *testing.T, store Pinger) *fiber.App {
	t.Helper()
	return newTestAppWithDeps(t, store, userCounterFunc(func(context.Context) (int64, error) { return 0, nil }))
}

func newTestAppWithDeps(t *testing.T, store Pinger, users UserCounter) *fiber.App {
	t.Helper()
	return New(Options{
		NestID:       testNestID,
		Name:         "Test Nest",
		Description:  "A test nest.",
		PublicURL:    "https://nest.example.test",
		PublicKey:    "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo",
		Version:      "test-version",
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:        store,
		Users:        users,
		ReadyTimeout: time.Second,
	})
}

func newTestApp(t *testing.T) *fiber.App {
	t.Helper()
	return newTestAppWithStore(t, nil)
}

func closeResponse(t *testing.T, body io.Closer) {
	t.Helper()
	if err := body.Close(); err != nil {
		t.Errorf("close response body: %v", err)
	}
}

func TestHealthz(t *testing.T) {
	app := newTestApp(t)

	resp, err := app.Test(httptest.NewRequest("GET", "/healthz", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
	}
	if got := resp.Header.Get("X-Request-ID"); got == "" {
		t.Error("X-Request-ID header is empty")
	}
	if got := resp.Header.Get("Huginn-Spec-Version"); got != version.SpecVersion {
		t.Errorf("Huginn-Spec-Version = %q, want %q", got, version.SpecVersion)
	}

	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "ok" {
		t.Errorf("status = %q, want ok", body.Status)
	}
}

func TestRequestIDIsReused(t *testing.T) {
	app := newTestApp(t)

	req := httptest.NewRequest("GET", "/healthz", nil)
	req.Header.Set("X-Request-ID", "test-request-id")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if got := resp.Header.Get("X-Request-ID"); got != "test-request-id" {
		t.Errorf("X-Request-ID = %q, want test-request-id", got)
	}
}

func TestRequestIDValidation(t *testing.T) {
	app := newTestApp(t)

	tests := []struct {
		name string
		id   string
	}{
		{name: "too long", id: strings.Repeat("a", 129)},
		{name: "unsafe bytes", id: "not a safe id"},
		{name: "empty after trim", id: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/healthz", nil)
			if tt.id != "" {
				req.Header.Set("X-Request-ID", tt.id)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer closeResponse(t, resp.Body)

			got := resp.Header.Get("X-Request-ID")
			if got == "" || !validRequestID(got) {
				t.Fatalf("generated request id %q is not valid", got)
			}
			if got == tt.id {
				t.Fatalf("invalid request id %q was honored", got)
			}
		})
	}
}

func TestReadyz(t *testing.T) {
	tests := []struct {
		name       string
		store      Pinger
		wantStatus int
		wantBody   string
	}{
		{
			name:       "database reachable",
			store:      pingerFunc(func(context.Context) error { return nil }),
			wantStatus: fiber.StatusOK,
			wantBody:   "ready",
		},
		{
			name:       "database unreachable",
			store:      pingerFunc(func(context.Context) error { return context.DeadlineExceeded }),
			wantStatus: fiber.StatusServiceUnavailable,
			wantBody:   "unavailable",
		},
		{
			name:       "no store configured",
			store:      nil,
			wantStatus: fiber.StatusServiceUnavailable,
			wantBody:   "unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestAppWithStore(t, tt.store)
			resp, err := app.Test(httptest.NewRequest("GET", "/readyz", nil))
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer closeResponse(t, resp.Body)

			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}

			var body struct {
				Status string `json:"status"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Status != tt.wantBody {
				t.Errorf("status = %q, want %q", body.Status, tt.wantBody)
			}
		})
	}
}

func TestReadyzHonorsTimeout(t *testing.T) {
	app := New(Options{
		Name: "Test Nest",
		Store: pingerFunc(func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}),
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		ReadyTimeout: 20 * time.Millisecond,
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/readyz", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if resp.StatusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusServiceUnavailable)
	}
}

func TestWellKnown(t *testing.T) {
	app := newTestApp(t)

	resp, err := app.Test(httptest.NewRequest("GET", "/.well-known/huginn", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
	}
	if got := resp.Header.Get("Cache-Control"); got != "public, max-age=300" {
		t.Errorf("cache-control = %q", got)
	}
	if got := resp.Header.Get("Huginn-Spec-Version"); got != version.SpecVersion {
		t.Errorf("Huginn-Spec-Version = %q", got)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	var doc wellKnownDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if doc.SpecVersion != version.SpecVersion {
		t.Errorf("spec_version = %q", doc.SpecVersion)
	}
	if doc.Nest.ID != testNestID || doc.Nest.Name != "Test Nest" {
		t.Errorf("nest = %+v", doc.Nest)
	}
	if doc.Nest.PublicURL != "https://nest.example.test" {
		t.Errorf("public_url = %q", doc.Nest.PublicURL)
	}
	if doc.Nest.Description == nil || *doc.Nest.Description != "A test nest." {
		t.Errorf("description = %v", doc.Nest.Description)
	}
	if doc.Nest.IconURL != nil {
		t.Errorf("icon_url = %v, want null", *doc.Nest.IconURL)
	}
	if doc.PublicKey != "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo" {
		t.Errorf("public_key = %q", doc.PublicKey)
	}
	if doc.Software.Name != "huginn-nest" || doc.Software.Version != "test-version" {
		t.Errorf("software = %+v", doc.Software)
	}
	if len(doc.API.Versions) != 1 || doc.API.Versions[0] != version.APIVersion {
		t.Errorf("api versions = %v", doc.API.Versions)
	}
	if doc.API.BaseURL != "https://nest.example.test/api/v1" {
		t.Errorf("api base_url = %q", doc.API.BaseURL)
	}
	if len(doc.Gateway.Versions) != 1 || doc.Gateway.Versions[0] != version.GatewayVersion {
		t.Errorf("gateway versions = %v", doc.Gateway.Versions)
	}
	if doc.Gateway.URL != "wss://nest.example.test/gateway/v1" {
		t.Errorf("gateway url = %q", doc.Gateway.URL)
	}

	wantFeatures := []string{"flock_registration", "lua", "media", "search", "video", "voice"}
	if len(doc.Features) != len(wantFeatures) {
		t.Errorf("features = %v, want exactly %v", doc.Features, wantFeatures)
	}
	for _, feature := range wantFeatures {
		enabled, ok := doc.Features[feature]
		if !ok {
			t.Errorf("features missing %q", feature)
		}
		want := feature == "flock_registration"
		if enabled != want {
			t.Errorf("feature %q = %v, want %v", feature, enabled, want)
		}
	}
	if doc.Limits.MessageLength != maxMessageLength {
		t.Errorf("message_length = %d", doc.Limits.MessageLength)
	}
	if doc.Limits.AttachmentMB != 25 {
		t.Errorf("attachment_mb = %d", doc.Limits.AttachmentMB)
	}
}

func TestDeprecatedWellKnownAlias(t *testing.T) {
	app := newTestApp(t)

	newResp, err := app.Test(httptest.NewRequest("GET", "/.well-known/huginn", nil))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	defer closeResponse(t, newResp.Body)
	newBody, err := io.ReadAll(newResp.Body)
	if err != nil {
		t.Fatalf("read new body: %v", err)
	}

	oldResp, err := app.Test(httptest.NewRequest("GET", "/.well-known/huginn-nest.json", nil))
	if err != nil {
		t.Fatalf("old request: %v", err)
	}
	defer closeResponse(t, oldResp.Body)
	oldBody, err := io.ReadAll(oldResp.Body)
	if err != nil {
		t.Fatalf("read old body: %v", err)
	}

	if string(oldBody) != string(newBody) {
		t.Errorf("deprecated alias differs from canonical document")
	}
}

func TestNestInfo(t *testing.T) {
	app := newTestAppWithDeps(t, nil, userCounterFunc(func(context.Context) (int64, error) {
		return 7, nil
	}))

	resp, err := app.Test(httptest.NewRequest("GET", "/api/v1/nest", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusOK)
	}

	var body nestInfoResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Nest.ID != testNestID {
		t.Errorf("nest id = %q", body.Nest.ID)
	}
	if body.Stats.Members != 7 {
		t.Errorf("members = %d, want 7", body.Stats.Members)
	}
	if body.Stats.Online != 0 {
		t.Errorf("online = %d, want 0", body.Stats.Online)
	}
	if len(body.APIVersions) != 1 || body.APIVersions[0] != version.APIVersion {
		t.Errorf("api_versions = %v", body.APIVersions)
	}
	if len(body.GatewayVersions) != 1 || body.GatewayVersions[0] != version.GatewayVersion {
		t.Errorf("gateway_versions = %v", body.GatewayVersions)
	}
	if body.Limits != (nestLimits{MessageLength: maxMessageLength, AttachmentMB: 25}) {
		t.Errorf("limits = %+v", body.Limits)
	}
}

func TestNotFoundIsJSONError(t *testing.T) {
	app := newTestApp(t)

	resp, err := app.Test(httptest.NewRequest("GET", "/does-not-exist", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusNotFound)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("content-type = %q, want application/json", got)
	}

	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var body errorEnvelope
	if err := json.Unmarshal(raw["error"], &body.Error); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if body.Error.Code != "not_found" {
		t.Errorf("error code = %q, want not_found", body.Error.Code)
	}
	if body.Error.RequestID == "" {
		t.Error("error request_id is empty")
	}
	if body.Error.RequestID != resp.Header.Get("X-Request-ID") {
		t.Errorf("request_id = %q, header = %q", body.Error.RequestID, resp.Header.Get("X-Request-ID"))
	}
	if _, ok := raw["error"]; !ok {
		t.Fatal("missing error object")
	}
	var errorFields map[string]json.RawMessage
	if err := json.Unmarshal(raw["error"], &errorFields); err != nil {
		t.Fatalf("decode error fields: %v", err)
	}
	details, ok := errorFields["details"]
	if !ok {
		t.Fatal("error envelope is missing details")
	}
	if string(details) != "null" {
		t.Errorf("details = %s, want null", details)
	}
}

func TestPanicIsRecovered(t *testing.T) {
	app := newTestApp(t)
	app.Get("/panic", func(fiber.Ctx) error {
		panic("boom")
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/panic", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer closeResponse(t, resp.Body)

	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", resp.StatusCode, fiber.StatusInternalServerError)
	}

	var body errorEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != "internal" {
		t.Errorf("error code = %q, want internal", body.Error.Code)
	}
	if strings.Contains(body.Error.Message, "boom") {
		t.Errorf("internal error leaked panic detail: %q", body.Error.Message)
	}
}
