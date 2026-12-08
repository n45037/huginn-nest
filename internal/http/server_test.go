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

type pingerFunc func(context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

func newTestAppWithStore(t *testing.T, store Pinger) *fiber.App {
	t.Helper()
	return New(Options{
		NestID:       "nst_01TESTNESTID0000000000000",
		Name:         "Test Nest",
		Description:  "A test nest.",
		PublicKey:    "test-public-key",
		Version:      "test-version",
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:        store,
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

	resp, err := app.Test(httptest.NewRequest("GET", "/.well-known/huginn-nest.json", nil))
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

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("decode: %v", err)
	}
	wantFields := []string{
		"nest_id", "name", "description", "icon", "version",
		"api", "gateway", "features", "limits", "public_key",
	}
	if len(fields) != len(wantFields) {
		t.Errorf("fields = %v, want exactly %v", mapKeys(fields), wantFields)
	}
	for _, field := range wantFields {
		if _, ok := fields[field]; !ok {
			t.Errorf("missing field %q", field)
		}
	}

	var doc struct {
		NestID      string          `json:"nest_id"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Icon        *string         `json:"icon"`
		Version     string          `json:"version"`
		API         versionSet      `json:"api"`
		Gateway     versionSet      `json:"gateway"`
		Features    map[string]bool `json:"features"`
		Limits      struct {
			MessageLength   int   `json:"message_length"`
			AttachmentBytes int64 `json:"attachment_bytes"`
			Channels        int   `json:"channels"`
		} `json:"limits"`
		PublicKey string `json:"public_key"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode document: %v", err)
	}

	if doc.NestID != "nst_01TESTNESTID0000000000000" {
		t.Errorf("nest_id = %q", doc.NestID)
	}
	if doc.Name != "Test Nest" {
		t.Errorf("name = %q", doc.Name)
	}
	if doc.Icon != nil {
		t.Errorf("icon = %v, want null", *doc.Icon)
	}
	if doc.Version != "test-version" {
		t.Errorf("version = %q", doc.Version)
	}
	if len(doc.API.Versions) != 1 || doc.API.Versions[0] != version.APIVersion {
		t.Errorf("api versions = %v", doc.API.Versions)
	}
	if len(doc.Gateway.Versions) != 1 || doc.Gateway.Versions[0] != version.GatewayVersion {
		t.Errorf("gateway versions = %v", doc.Gateway.Versions)
	}
	if doc.PublicKey != "test-public-key" {
		t.Errorf("public_key = %q", doc.PublicKey)
	}

	wantFeatures := []string{"text", "voice", "video", "attachments", "lua", "retention"}
	if len(doc.Features) != len(wantFeatures) {
		t.Errorf("features = %v, want exactly %v", doc.Features, wantFeatures)
	}
	for _, feature := range wantFeatures {
		enabled, ok := doc.Features[feature]
		if !ok {
			t.Errorf("features missing %q", feature)
		}
		if enabled {
			t.Errorf("feature %q is true in N01, want false", feature)
		}
	}

	if doc.Limits.MessageLength != draftMaxMessageLength {
		t.Errorf("message_length = %d", doc.Limits.MessageLength)
	}
	if doc.Limits.AttachmentBytes != draftMaxAttachmentBytes {
		t.Errorf("attachment_bytes = %d", doc.Limits.AttachmentBytes)
	}
	if doc.Limits.Channels != draftMaxChannels {
		t.Errorf("channels = %d", doc.Limits.Channels)
	}
}

func TestNestInfoMatchesWellKnown(t *testing.T) {
	app := newTestApp(t)

	wellKnown, err := app.Test(httptest.NewRequest("GET", "/.well-known/huginn-nest.json", nil))
	if err != nil {
		t.Fatalf("well-known request: %v", err)
	}
	defer closeResponse(t, wellKnown.Body)
	wellKnownBody, err := io.ReadAll(wellKnown.Body)
	if err != nil {
		t.Fatalf("read well-known: %v", err)
	}

	info, err := app.Test(httptest.NewRequest("GET", "/api/v1/nest", nil))
	if err != nil {
		t.Fatalf("nest request: %v", err)
	}
	defer closeResponse(t, info.Body)
	infoBody, err := io.ReadAll(info.Body)
	if err != nil {
		t.Fatalf("read nest info: %v", err)
	}

	if info.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want %d", info.StatusCode, fiber.StatusOK)
	}
	if string(infoBody) != string(wellKnownBody) {
		t.Errorf("nest info differs from well-known:\n%s\n%s", infoBody, wellKnownBody)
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

	var body errorEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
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
	if body.Error.Code != "internal_error" {
		t.Errorf("error code = %q, want internal_error", body.Error.Code)
	}
	if strings.Contains(body.Error.Message, "boom") {
		t.Errorf("internal error leaked panic detail: %q", body.Error.Message)
	}
}

func mapKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}
