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
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/media"
	"github.com/huginn/huginn-nest/internal/permissions"
)

const (
	missingChannelID = "chn_01ARZ3NDEKTSV4RRFFQ69G5FAZ"
	missingUserID    = "usr_01ARZ3NDEKTSV4RRFFQ69G5FAZ"
)

func createVoiceChannelHTTP(t *testing.T, env *authTestEnv, token, name string) channelResponse {
	t.Helper()
	room := createRoomHTTP(t, env, token, "Voice "+name, nil)
	return createChannelHTTP(t, env, token, room.ID, "voice", name)
}

func joinVoiceHTTP(t *testing.T, env *authTestEnv, token, channelID string, body any) *http.Response {
	t.Helper()
	return requestJSON(t, env.app, "POST", "/api/v1/channels/"+channelID+"/voice", body, token)
}

func decodeVoiceSession(t *testing.T, resp *http.Response, wantStatus int) media.Session {
	t.Helper()
	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, want %d, body = %s", resp.StatusCode, wantStatus, readAll(t, resp))
	}
	return decodeBody[media.Session](t, resp)
}

func grantRole(t *testing.T, env *authTestEnv, userID string, token string, name string, position int, perms permissions.Set) roleResponse {
	t.Helper()
	role := createRoleHTTP(t, env, token, map[string]any{
		"name":        name,
		"permissions": strconv.FormatUint(uint64(perms), 10),
		"position":    position,
	})
	if err := env.store.AddMemberRole(context.Background(), userID, role.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	return role
}

func TestVoiceHTTPRequiresAuth(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := ownerToken(t, env)
	channel := createVoiceChannelHTTP(t, env, owner, "General")

	for _, request := range []struct {
		method string
		path   string
		body   any
	}{
		{method: "GET", path: "/api/v1/channels/" + channel.ID + "/voice"},
		{method: "POST", path: "/api/v1/channels/" + channel.ID + "/voice"},
		{method: "PATCH", path: "/api/v1/channels/" + channel.ID + "/voice", body: map[string]any{"self_mute": true}},
		{method: "DELETE", path: "/api/v1/channels/" + channel.ID + "/voice"},
		{method: "PATCH", path: "/api/v1/channels/" + channel.ID + "/voice/" + missingChannelID, body: map[string]any{"server_mute": true}},
	} {
		resp := requestJSON(t, env.app, request.method, request.path, request.body, "")
		if resp.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("%s %s status = %d, want 401", request.method, request.path, resp.StatusCode)
		}
	}
}

func TestVoiceHTTPJoinUpdateLeave(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := ownerToken(t, env)
	channel := createVoiceChannelHTTP(t, env, owner, "General")

	session := decodeVoiceSession(t, joinVoiceHTTP(t, env, owner, channel.ID, nil), fiber.StatusCreated)
	if !session.Polite {
		t.Error("polite = false, want true")
	}
	if session.ChannelID != channel.ID || session.VoiceSessionID == "" {
		t.Errorf("session = %+v", session)
	}
	if session.ICEServers == nil || len(session.ICEServers) != 0 {
		t.Errorf("ice_servers = %#v, want an empty array", session.ICEServers)
	}
	if len(session.Participants) != 1 || session.Participants[0].UserID != session.UserID {
		t.Errorf("participants = %+v", session.Participants)
	}
	if session.Media.Opus.SampleRateHz != 48000 || session.Media.MaxParticipants != 50 ||
		len(session.Media.VideoCodecs) != 2 || session.Media.VideoCodecs[0] != "vp8" || session.Media.VideoCodecs[1] != "vp9" {
		t.Errorf("media = %+v", session.Media)
	}

	rejoin := decodeVoiceSession(t, joinVoiceHTTP(t, env, owner, channel.ID, map[string]any{}), fiber.StatusOK)
	if rejoin.VoiceSessionID != session.VoiceSessionID {
		t.Fatalf("rejoin session = %q, want %q", rejoin.VoiceSessionID, session.VoiceSessionID)
	}

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice", map[string]any{"self_mute": true, "self_deaf": true}, owner)
	updated := decodeVoiceSession(t, resp, fiber.StatusOK)
	if !updated.SelfMute || !updated.SelfDeaf {
		t.Fatalf("update = %+v", updated)
	}
	if updated.VoiceSessionID != session.VoiceSessionID {
		t.Fatalf("update changed the session")
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice", map[string]any{}, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("empty update status = %d, want 400", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channel.ID+"/voice", nil, owner)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("leave status = %d, want 204", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channel.ID+"/voice", nil, owner)
	roster := decodeBody[media.Roster](t, resp)
	if resp.StatusCode != fiber.StatusOK || len(roster.Participants) != 0 {
		t.Fatalf("roster after leave = %d %+v", resp.StatusCode, roster)
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channel.ID+"/voice", nil, owner)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("second leave status = %d, want 204", resp.StatusCode)
	}
}

func TestVoiceHTTPChannelValidation(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := ownerToken(t, env)
	room := createRoomHTTP(t, env, owner, "General", nil)
	text := createChannelHTTP(t, env, owner, room.ID, "text", "general")

	for _, request := range []struct {
		method string
		path   string
		body   any
	}{
		{method: "GET", path: "/api/v1/channels/" + text.ID + "/voice"},
		{method: "POST", path: "/api/v1/channels/" + text.ID + "/voice"},
		{method: "GET", path: "/api/v1/channels/" + missingChannelID + "/voice"},
		{method: "POST", path: "/api/v1/channels/" + missingChannelID + "/voice"},
	} {
		resp := requestJSON(t, env.app, request.method, request.path, request.body, owner)
		want := fiber.StatusBadRequest
		if strings.Contains(request.path, missingChannelID) {
			want = fiber.StatusNotFound
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s status = %d, want %d", request.method, request.path, resp.StatusCode, want)
		}
	}

	voice := createVoiceChannelHTTP(t, env, owner, "General")
	raw := `{"self_mute":"yes"}`
	req := httptest.NewRequest("POST", "/api/v1/channels/"+voice.ID+"/voice", strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+owner)
	resp, err := env.app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("invalid JSON status = %d, want 400", resp.StatusCode)
	}

	req = httptest.NewRequest("POST", "/api/v1/channels/"+voice.ID+"/voice", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+owner)
	resp, err = env.app.Test(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != fiber.StatusUnsupportedMediaType {
		t.Fatalf("text body status = %d, want 415", resp.StatusCode)
	}
}

func TestVoiceHTTPPermissionsAndHiddenChannel(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := ownerToken(t, env)
	_, member := registerAs(t, env, "member")
	channel := createVoiceChannelHTTP(t, env, owner, "General")

	// The default @everyone role has VIEW_CHANNEL but no CONNECT.
	resp := joinVoiceHTTP(t, env, member.AccessToken, channel.ID, nil)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member join without CONNECT status = %d, want 403", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channel.ID+"/voice", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("member roster status = %d, want 200", resp.StatusCode)
	}

	grantRole(t, env, member.User.ID, owner, "Voice", 10, permissions.Connect|permissions.Speak)
	resp = joinVoiceHTTP(t, env, member.AccessToken, channel.ID, nil)
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("member join with CONNECT status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}

	// STREAM is required for self_video and self_stream.
	resp = joinVoiceHTTP(t, env, member.AccessToken, channel.ID, map[string]any{"self_video": true})
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("self_video without STREAM status = %d, want 403", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice", map[string]any{"self_stream": true}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("self_stream without STREAM status = %d, want 403", resp.StatusCode)
	}

	hidden := createRoleHTTP(t, env, owner, map[string]any{
		"name":        "Hidden",
		"permissions": "0",
		"position":    20,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, hidden.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	if err := env.store.SetChannelRoleOverwrite(context.Background(), channel.ID, hidden.ID,
		uint64(permissions.Connect), uint64(permissions.ViewChannel)); err != nil {
		t.Fatalf("SetChannelRoleOverwrite: %v", err)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channel.ID+"/voice", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden roster status = %d, want 404", resp.StatusCode)
	}
	resp = joinVoiceHTTP(t, env, member.AccessToken, channel.ID, nil)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden join status = %d, want 404", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channel.ID+"/voice", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden leave status = %d, want 404", resp.StatusCode)
	}
}

func TestVoiceHTTPModeration(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	_, moderator := registerAs(t, env, "moderator")
	channel := createVoiceChannelHTTP(t, env, owner.AccessToken, "General")

	grantRole(t, env, member.User.ID, owner.AccessToken, "Voice", 10, permissions.Connect|permissions.Speak)
	grantRole(t, env, moderator.User.ID, owner.AccessToken, "Voice Mod", 20, permissions.Connect|permissions.Speak|permissions.MuteMembers|permissions.DeafenMembers)

	if resp := joinVoiceHTTP(t, env, owner.AccessToken, channel.ID, nil); resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("owner join status = %d", resp.StatusCode)
	}
	if resp := joinVoiceHTTP(t, env, member.AccessToken, channel.ID, nil); resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("member join status = %d", resp.StatusCode)
	}
	if resp := joinVoiceHTTP(t, env, moderator.AccessToken, channel.ID, nil); resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("moderator join status = %d", resp.StatusCode)
	}

	// The member lacks MUTE_MEMBERS entirely.
	resp := requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice/"+moderator.User.ID,
		map[string]any{"server_mute": true}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member moderation status = %d, want 403", resp.StatusCode)
	}

	// The moderator outranks the member but not the owner.
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice/"+owner.User.ID,
		map[string]any{"server_mute": true}, moderator.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("moderator outrank status = %d, want 403", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice/"+member.User.ID,
		map[string]any{"server_mute": true, "server_deaf": true}, moderator.AccessToken)
	state := decodeBody[media.VoiceState](t, resp)
	if resp.StatusCode != fiber.StatusOK || !state.ServerMute || !state.ServerDeaf {
		t.Fatalf("moderation = %d %+v", resp.StatusCode, state)
	}
	if state.ChannelID == nil || *state.ChannelID != channel.ID {
		t.Fatalf("moderation channel = %v", state.ChannelID)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channel.ID+"/voice", nil, owner.AccessToken)
	roster := decodeBody[media.Roster](t, resp)
	if len(roster.Participants) != 3 {
		t.Fatalf("roster = %+v", roster.Participants)
	}
	for _, participant := range roster.Participants {
		if participant.UserID == member.User.ID && (!participant.ServerMute || !participant.ServerDeaf) {
			t.Fatalf("roster did not apply moderation: %+v", participant)
		}
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice/"+missingUserID,
		map[string]any{"server_mute": true}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("moderation of absent target status = %d, want 409", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channel.ID+"/voice/"+member.User.ID,
		map[string]any{}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("empty moderation status = %d, want 400", resp.StatusCode)
	}
}

func TestVoiceHTTPMove(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := ownerToken(t, env)
	first := createVoiceChannelHTTP(t, env, owner, "First")
	second := createVoiceChannelHTTP(t, env, owner, "Second")
	session := decodeVoiceSession(t, joinVoiceHTTP(t, env, owner, first.ID, nil), fiber.StatusCreated)
	moved := decodeVoiceSession(t, joinVoiceHTTP(t, env, owner, second.ID, nil), fiber.StatusCreated)
	if moved.VoiceSessionID == session.VoiceSessionID {
		t.Fatal("move kept the old voice_session_id")
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/channels/"+first.ID+"/voice", nil, owner)
	oldRoster := decodeBody[media.Roster](t, resp)
	if len(oldRoster.Participants) != 0 {
		t.Fatalf("old channel roster = %+v", oldRoster.Participants)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+second.ID+"/voice", nil, owner)
	newRoster := decodeBody[media.Roster](t, resp)
	if len(newRoster.Participants) != 1 || newRoster.Participants[0].VoiceSessionID != moved.VoiceSessionID {
		t.Fatalf("new channel roster = %+v", newRoster.Participants)
	}

	// Updating the old channel is a conflict.
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+first.ID+"/voice", map[string]any{"self_mute": true}, owner)
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("old channel update status = %d, want 409", resp.StatusCode)
	}
}

func TestVoiceHTTPDisabled(t *testing.T) {
	env := newVoiceTestEnv(t, false)
	owner := ownerToken(t, env)
	channel := createVoiceChannelHTTP(t, env, owner, "General")

	resp := joinVoiceHTTP(t, env, owner, channel.ID, nil)
	if resp.StatusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("disabled join status = %d, want 503", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "voice_unavailable" {
		t.Fatalf("disabled code = %q", body.Error.Code)
	}
	details, ok := body.Error.Details.(map[string]any)
	if !ok || details["reason"] != "disabled" {
		t.Fatalf("disabled details = %#v", body.Error.Details)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channel.ID+"/voice", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("disabled roster status = %d, want 200", resp.StatusCode)
	}
}

func TestFeaturesForBuild(t *testing.T) {
	for _, mediaEnabled := range []bool{true, false} {
		for _, videoEnabled := range []bool{true, false} {
			features := featuresForBuild(mediaEnabled, videoEnabled, false)
			if features["media"] != mediaEnabled || features["voice"] != mediaEnabled {
				t.Errorf("media=%v video=%v features = %v", mediaEnabled, videoEnabled, features)
			}
			wantVideo := mediaEnabled && videoEnabled
			if features["video"] != wantVideo {
				t.Errorf("media=%v video=%v video feature = %v, want %v", mediaEnabled, videoEnabled, features["video"], wantVideo)
			}
		}
	}

	env := newVoiceTestEnv(t, true)
	resp := requestJSON(t, env.app, "GET", "/api/v1/nest", nil, "")
	info := decodeBody[nestInfoResponse](t, resp)
	if !info.Features["media"] || !info.Features["voice"] || !info.Features["video"] {
		t.Fatalf("nest features = %v", info.Features)
	}
}

func TestVoiceHTTPStateShape(t *testing.T) {
	env := newVoiceTestEnv(t, true)
	owner := ownerToken(t, env)
	channel := createVoiceChannelHTTP(t, env, owner, "General")
	joinVoiceHTTP(t, env, owner, channel.ID, nil)

	resp := requestJSON(t, env.app, "GET", "/api/v1/channels/"+channel.ID+"/voice", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("roster status = %d", resp.StatusCode)
	}
	raw, err := json.Marshal(decodeBody[media.Roster](t, resp))
	if err != nil {
		t.Fatalf("marshal roster: %v", err)
	}
	for _, field := range []string{
		`"channel_id"`, `"participants"`, `"user_id"`, `"self_mute"`, `"self_deaf"`,
		`"server_mute"`, `"server_deaf"`, `"voice_session_id"`, `"self_video"`, `"self_stream"`,
	} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("roster missing %s: %s", field, raw)
		}
	}
	if strings.Contains(strings.ToLower(string(raw)), "credential") {
		t.Fatalf("roster leaked credentials: %s", raw)
	}
}
