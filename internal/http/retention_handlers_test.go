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
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/retention"
)

// retentionSpy wraps the real worker so tests can count Notify calls while
// still exercising real settings validation and persistence.
type retentionSpy struct {
	*retention.Worker
	notifications atomic.Int64
}

func (s *retentionSpy) Notify() {
	s.notifications.Add(1)
	s.Worker.Notify()
}

func TestRetentionHTTPDefaultsAndOwnerOnly(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/retention", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	status := decodeBody[retentionStatusResponse](t, resp)
	want := retentionSettingsResponse{Enabled: false, MaxMessages: 100000, BatchSize: 1000, CheckIntervalMS: 30000}
	if status.Settings != want {
		t.Fatalf("settings = %+v, want %+v", status.Settings, want)
	}
	if status.MessageCount != 0 || status.LastEvictedAt != nil || status.LastReconciledAt != nil {
		t.Fatalf("status = %+v", status)
	}

	_, memberPair := registerAs(t, env, "member")
	member := memberPair.AccessToken
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/retention", nil, member)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member GET status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "forbidden" {
		t.Fatalf("member GET code = %q", body.Error.Code)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/retention", map[string]any{"enabled": true}, member)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member PATCH status = %d", resp.StatusCode)
	}
}

func TestRetentionHTTPUpdateAndValidation(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/nest/retention", map[string]any{
		"enabled":           true,
		"max_messages":      500,
		"batch_size":        50,
		"check_interval_ms": 5000,
	}, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	status := decodeBody[retentionStatusResponse](t, resp)
	want := retentionSettingsResponse{Enabled: true, MaxMessages: 500, BatchSize: 50, CheckIntervalMS: 5000}
	if status.Settings != want {
		t.Fatalf("settings = %+v, want %+v", status.Settings, want)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/retention", map[string]any{"batch_size": 501}, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("invalid batch status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	details, ok := body.Error.Details.(map[string]any)
	if !ok || details["field"] != "batch_size" {
		t.Fatalf("invalid batch details = %#v", body.Error.Details)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/retention", map[string]any{}, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("empty update status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	details, ok = body.Error.Details.(map[string]any)
	if !ok || details["field"] != "request" {
		t.Fatalf("empty update details = %#v", body.Error.Details)
	}

	for _, invalid := range []map[string]any{
		{"max_messages": 99},
		{"batch_size": 10001},
		{"check_interval_ms": 999},
	} {
		resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/retention", invalid, owner)
		if resp.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("invalid %v status = %d", invalid, resp.StatusCode)
		}
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/retention", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("final GET status = %d", resp.StatusCode)
	}
	status = decodeBody[retentionStatusResponse](t, resp)
	if status.Settings != want {
		t.Fatalf("settings after rejected updates = %+v, want %+v", status.Settings, want)
	}
}

func TestRetentionHTTPMessageCount(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)

	var messageIDs []string
	for i := 0; i < 3; i++ {
		message := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
			"content": "retention message",
			"nonce":   "nonce-retention-http-" + string(rune('a'+i)),
		}), fiber.StatusCreated)
		messageIDs = append(messageIDs, message.ID)
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/retention", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("GET status = %d", resp.StatusCode)
	}
	status := decodeBody[retentionStatusResponse](t, resp)
	if status.MessageCount != 3 {
		t.Fatalf("message_count = %d, want 3", status.MessageCount)
	}

	resp = requestJSON(t, env.app, "DELETE",
		"/api/v1/channels/"+channelID+"/messages/"+messageIDs[0], nil, owner)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/retention", nil, owner)
	status = decodeBody[retentionStatusResponse](t, resp)
	if status.MessageCount != 2 {
		t.Fatalf("message_count after delete = %d, want 2", status.MessageCount)
	}
}

func TestRetentionHTTPNotifyOnNewMessagesOnly(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)

	body := map[string]any{"content": "notify", "nonce": "nonce-retention-notify"}
	first := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, body), fiber.StatusCreated)
	if got := env.retention.notifications.Load(); got != 1 {
		t.Fatalf("notifications after create = %d, want 1", got)
	}
	replay := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, body), fiber.StatusOK)
	if replay.ID != first.ID {
		t.Fatalf("replay id = %q, want %q", replay.ID, first.ID)
	}
	if got := env.retention.notifications.Load(); got != 1 {
		t.Fatalf("notifications after replay = %d, want 1", got)
	}

	decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "second",
		"nonce":   "nonce-retention-notify-2",
	}), fiber.StatusCreated)
	if got := env.retention.notifications.Load(); got != 2 {
		t.Fatalf("notifications after second create = %d, want 2", got)
	}
}

func TestRetentionHTTPRequiresAuth(t *testing.T) {
	env := newAuthTestEnv(t, true)
	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/retention", nil, "")
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", resp.StatusCode)
	}
}
