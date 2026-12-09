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
	"encoding/json"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestProfileSelfUpdateAndLookup(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/users/@me", map[string]any{
		"display_name": "Ada L.",
		"avatar_url":   "https://cdn.example.test/ada.png",
	}, pair.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("profile update status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	profile := decodeBody[userProfileResponse](t, resp)
	if profile.DisplayName != "Ada L." || profile.AvatarURL == nil || *profile.AvatarURL != "https://cdn.example.test/ada.png" {
		t.Fatalf("profile = %+v", profile)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/users/"+pair.User.ID, nil, pair.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("profile lookup status = %d", resp.StatusCode)
	}
	lookedUp := decodeBody[userProfileResponse](t, resp)
	if lookedUp.ID != pair.User.ID || lookedUp.DisplayName != "Ada L." {
		t.Fatalf("lookup = %+v", lookedUp)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/users/@me", map[string]any{"display_name": ""}, pair.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("empty display name status = %d", resp.StatusCode)
	}
}

func TestNestMetadataUpdateIsOwnerOnly(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/nest", map[string]any{"name": "Nope"}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member nest update status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest", map[string]any{
		"name":        "Renamed Nest",
		"description": "Updated.",
		"icon_url":    "https://cdn.example.test/nest.png",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("owner nest update status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	summary := decodeBody[nestSummary](t, resp)
	if summary.Name != "Renamed Nest" || summary.Description == nil || *summary.Description != "Updated." {
		t.Fatalf("summary = %+v", summary)
	}
	if summary.IconURL == nil || *summary.IconURL != "https://cdn.example.test/nest.png" {
		t.Fatalf("icon_url = %v", summary.IconURL)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest", nil, "")
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("nest info status = %d", resp.StatusCode)
	}
	info := decodeBody[nestInfoResponse](t, resp)
	if info.Nest.Name != "Renamed Nest" || info.Nest.Description == nil || *info.Nest.Description != "Updated." {
		t.Fatalf("nest info = %+v", info.Nest)
	}
}

func TestTypingTriggerEmitsAndRateLimits(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")
	channelID := newMessageChannelHTTP(t, env, pair.AccessToken)
	conn, _ := dialGateway(t, env, pair.AccessToken)

	resp := requestJSON(t, env.app, "POST", "/api/v1/channels/"+channelID+"/typing", nil, pair.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("typing status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	eventData := readGatewayEvent(t, conn, "typing.start")
	var event typingStartEvent
	if err := json.Unmarshal(eventData, &event); err != nil {
		t.Fatalf("decode typing.start: %v", err)
	}
	if event.ChannelID != channelID || event.UserID != pair.User.ID || event.ExpiresAt == "" {
		t.Fatalf("typing event = %+v", event)
	}

	resp = requestJSON(t, env.app, "POST", "/api/v1/channels/"+channelID+"/typing", nil, pair.AccessToken)
	if resp.StatusCode != fiber.StatusTooManyRequests {
		t.Fatalf("second typing status = %d, want 429", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 response is missing Retry-After")
	}
}

func TestRoomAndChannelEvents(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	conn, _ := dialGateway(t, env, owner.AccessToken)

	room := createRoomHTTP(t, env, owner.AccessToken, "Events", nil)
	roomCreate := readGatewayEvent(t, conn, "room.create")
	var createdRoom roomResponse
	if err := json.Unmarshal(roomCreate, &createdRoom); err != nil {
		t.Fatalf("decode room.create: %v", err)
	}
	if createdRoom.ID != room.ID {
		t.Fatalf("room.create id = %q, want %q", createdRoom.ID, room.ID)
	}

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/nest/rooms/"+room.ID, map[string]any{"name": "Events 2"}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("room update status = %d", resp.StatusCode)
	}
	readGatewayEvent(t, conn, "room.update")

	channel := createChannelHTTP(t, env, owner.AccessToken, room.ID, "text", "events")
	channelCreate := readGatewayEvent(t, conn, "channel.create")
	var createdChannel channelResponse
	if err := json.Unmarshal(channelCreate, &createdChannel); err != nil {
		t.Fatalf("decode channel.create: %v", err)
	}
	if createdChannel.ID != channel.ID {
		t.Fatalf("channel.create id = %q, want %q", createdChannel.ID, channel.ID)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/channels/"+channel.ID, map[string]any{"name": "events-2"}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("channel update status = %d", resp.StatusCode)
	}
	readGatewayEvent(t, conn, "channel.update")

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/channels/"+channel.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("channel delete status = %d", resp.StatusCode)
	}
	readGatewayEvent(t, conn, "channel.delete")

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/rooms/"+room.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("room delete status = %d", resp.StatusCode)
	}
	readGatewayEvent(t, conn, "room.delete")
}
