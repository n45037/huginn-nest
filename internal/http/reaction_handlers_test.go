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
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func reactionPath(channelID, messageID, emoji string) string {
	return "/api/v1/channels/" + channelID + "/messages/" + messageID + "/reactions/" + url.PathEscape(emoji) + "/@me"
}

func TestReactionHTTPAndEvents(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	_, other := registerAs(t, env, "other")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)
	message := decodeMessage(t, sendMessageHTTP(t, env, owner.AccessToken, channelID, map[string]any{
		"content": "react",
		"nonce":   "nonce-reaction-http-0001",
	}), fiber.StatusCreated)

	conn, _ := dialGateway(t, env, owner.AccessToken)

	resp := requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, "👍"), nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("owner reaction status = %d", resp.StatusCode)
	}
	eventData := readGatewayEvent(t, conn, "reaction.add")
	var added reactionEvent
	if err := json.Unmarshal(eventData, &added); err != nil {
		t.Fatalf("decode reaction.add: %v", err)
	}
	if added.ChannelID != channelID || added.MessageID != message.ID ||
		added.UserID != owner.User.ID || added.Emoji != "👍" || added.Count != 1 {
		t.Fatalf("reaction.add = %+v", added)
	}

	resp = requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, "👍"), nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("member reaction status = %d", resp.StatusCode)
	}
	eventData = readGatewayEvent(t, conn, "reaction.add")
	if err := json.Unmarshal(eventData, &added); err != nil {
		t.Fatalf("decode second reaction.add: %v", err)
	}
	if added.UserID != member.User.ID || added.Count != 2 {
		t.Fatalf("second reaction.add = %+v", added)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("get status = %d", resp.StatusCode)
	}
	memberView := decodeBody[messageResponse](t, resp)
	if len(memberView.Reactions) != 1 || memberView.Reactions[0].Emoji != "👍" ||
		memberView.Reactions[0].Count != 2 || !memberView.Reactions[0].Me {
		t.Fatalf("member reactions = %+v", memberView.Reactions)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, other.AccessToken)
	otherView := decodeBody[messageResponse](t, resp)
	if len(otherView.Reactions) != 1 || otherView.Reactions[0].Count != 2 || otherView.Reactions[0].Me {
		t.Fatalf("other reactions = %+v", otherView.Reactions)
	}

	resp = requestJSON(t, env.app, "DELETE", reactionPath(channelID, message.ID, "👍"), nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("member remove status = %d", resp.StatusCode)
	}
	eventData = readGatewayEvent(t, conn, "reaction.remove")
	var removed reactionEvent
	if err := json.Unmarshal(eventData, &removed); err != nil {
		t.Fatalf("decode reaction.remove: %v", err)
	}
	if removed.UserID != member.User.ID || removed.Count != 1 {
		t.Fatalf("reaction.remove = %+v", removed)
	}

	resp = requestJSON(t, env.app, "DELETE", reactionPath(channelID, message.ID, "👍"), nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("owner remove status = %d", resp.StatusCode)
	}
	eventData = readGatewayEvent(t, conn, "reaction.remove")
	if err := json.Unmarshal(eventData, &removed); err != nil {
		t.Fatalf("decode final reaction.remove: %v", err)
	}
	if removed.UserID != owner.User.ID || removed.Count != 0 {
		t.Fatalf("final reaction.remove = %+v", removed)
	}
}

func TestReactionHTTPValidationAndExactEmoji(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)
	message := decodeMessage(t, sendMessageHTTP(t, env, owner.AccessToken, channelID, map[string]any{
		"content": "emoji",
		"nonce":   "nonce-reaction-http-0002",
	}), fiber.StatusCreated)

	resp := requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, strings.Repeat("x", 65)), nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("long emoji status = %d, want 400", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, "\x00"), nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest && resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("control emoji status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "PUT", reactionPath(channelID, "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV", "👍"), nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("missing message status = %d, want 404", resp.StatusCode)
	}

	if resp = requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, "👍"), nil, owner.AccessToken); resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("plain emoji status = %d", resp.StatusCode)
	}
	if resp = requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, "👍️"), nil, owner.AccessToken); resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("variation emoji status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, owner.AccessToken)
	view := decodeBody[messageResponse](t, resp)
	if len(view.Reactions) != 2 {
		t.Fatalf("exact emoji reactions = %+v", view.Reactions)
	}
	if !view.Reactions[0].Me || !view.Reactions[1].Me {
		t.Fatalf("exact emoji me = %+v", view.Reactions)
	}

	noView := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "NoView",
		"permissions": "0",
		"position":    10,
	})
	if err := env.store.AddMemberRole(t.Context(), member.User.ID, noView.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	if err := env.store.SetChannelRoleOverwrite(t.Context(), channelID, noView.ID, 0, uint64(1)); err != nil {
		t.Fatalf("SetChannelRoleOverwrite: %v", err)
	}
	resp = requestJSON(t, env.app, "PUT", reactionPath(channelID, message.ID, "👍"), nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden reaction status = %d, want 404", resp.StatusCode)
	}
}
