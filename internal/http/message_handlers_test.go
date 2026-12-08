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
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

type messagePage struct {
	Items []messageResponse `json:"items"`
	Page  pageInfo          `json:"page"`
}

func newMessageChannelHTTP(t *testing.T, env *authTestEnv, token string) string {
	t.Helper()
	room := createRoomHTTP(t, env, token, "General", nil)
	channel := createChannelHTTP(t, env, token, room.ID, "text", "general")
	return channel.ID
}

func sendMessageHTTP(t *testing.T, env *authTestEnv, token, channelID string, body map[string]any) *http.Response {
	t.Helper()
	return requestJSON(t, env.app, "POST", "/api/v1/channels/"+channelID+"/messages", body, token)
}

func decodeMessage(t *testing.T, resp *http.Response, wantStatus int) messageResponse {
	t.Helper()
	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, want %d, body = %s", resp.StatusCode, wantStatus, readAll(t, resp))
	}
	return decodeBody[messageResponse](t, resp)
}

func TestMessageHTTPCreateGetAndShape(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)

	resp := sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "hello",
		"nonce":   "nonce-http-create-001",
	})
	message := decodeMessage(t, resp, fiber.StatusCreated)
	if message.ID == "" || message.ChannelID != channelID || message.Content != "hello" {
		t.Fatalf("message = %+v", message)
	}
	if message.Author.ID == "" || message.Author.DisplayName == "" {
		t.Fatalf("author = %+v", message.Author)
	}
	if string(message.Embeds) != "[]" || len(message.Attachments) != 0 || len(message.Reactions) != 0 {
		t.Fatalf("arrays = embeds:%s attachments:%v reactions:%v", message.Embeds, message.Attachments, message.Reactions)
	}
	if message.Mentions == nil || len(message.Mentions) != 0 {
		t.Fatalf("mentions = %+v", message.Mentions)
	}
	if message.ReplyTo != nil || message.EditedAt != nil || message.MentionEveryone {
		t.Fatalf("message flags = %+v", message)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", message.CreatedAt); err != nil {
		t.Fatalf("created_at = %q: %v", message.CreatedAt, err)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	page := decodeBody[messagePage](t, resp)
	if len(page.Items) != 1 || page.Items[0].ID != message.ID {
		t.Fatalf("page = %+v", page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("get status = %d", resp.StatusCode)
	}
	got := decodeBody[messageResponse](t, resp)
	if got.ID != message.ID {
		t.Fatalf("got = %+v", got)
	}
}

func TestMessageHTTPNonceReplayAndConflict(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)

	body := map[string]any{"content": "one", "nonce": "nonce-http-replay-01"}
	first := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, body), fiber.StatusCreated)
	replay := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, body), fiber.StatusOK)
	if replay.ID != first.ID {
		t.Fatalf("replay id = %q, want %q", replay.ID, first.ID)
	}

	resp := sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "different",
		"nonce":   "nonce-http-replay-01",
	})
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("conflict status = %d", resp.StatusCode)
	}
	bodyErr := decodeBody[errorEnvelope](t, resp)
	if bodyErr.Error.Code != "nonce_conflict" {
		t.Errorf("conflict code = %q", bodyErr.Error.Code)
	}
	details, ok := bodyErr.Error.Details.(map[string]any)
	if !ok || details["message_id"] != first.ID {
		t.Errorf("conflict details = %#v", bodyErr.Error.Details)
	}
}

func TestMessageHTTPPermissionsAndEdits(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)
	_, member := registerAs(t, env, "member")

	ownerMessage := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "owner message",
		"nonce":   "nonce-http-perm-0001",
	}), fiber.StatusCreated)

	memberMessage := decodeMessage(t, sendMessageHTTP(t, env, member.AccessToken, channelID, map[string]any{
		"content": "member message",
		"nonce":   "nonce-http-perm-0002",
	}), fiber.StatusCreated)

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channelID+"/messages/"+ownerMessage.ID, map[string]any{
		"content": "hijacked",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member edit status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channelID+"/messages/"+memberMessage.ID, map[string]any{
		"content": "edited by owner",
	}, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("owner edit status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	edited := decodeBody[messageResponse](t, resp)
	if edited.Content != "edited by owner" || edited.EditedAt == nil {
		t.Fatalf("edited = %+v", edited)
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channelID+"/messages/"+memberMessage.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("member delete status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channelID+"/messages/"+memberMessage.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("idempotent delete status = %d", resp.StatusCode)
	}
}

func TestMessageHTTPPagination(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)
	otherChannel := createChannelHTTP(t, env, owner, createRoomHTTP(t, env, owner, "Other", nil).ID, "text", "other")

	sent := make([]messageResponse, 0, 5)
	for i := 0; i < 5; i++ {
		sent = append(sent, decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
			"content": fmt.Sprintf("message-%d", i),
			"nonce":   fmt.Sprintf("nonce-http-page-%04d", i),
		}), fiber.StatusCreated))
		env.clock.now = env.clock.now.Add(time.Second)
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?limit=2", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("newest status = %d", resp.StatusCode)
	}
	newest := decodeBody[messagePage](t, resp)
	if len(newest.Items) != 2 || newest.Items[0].ID != sent[3].ID || newest.Items[1].ID != sent[4].ID {
		t.Fatalf("newest = %+v", newest.Items)
	}
	if newest.Page.Prev == nil || newest.Page.Next != nil || !newest.Page.HasMore {
		t.Fatalf("newest page = %+v", newest.Page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?limit=2&before="+*newest.Page.Prev, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("before status = %d", resp.StatusCode)
	}
	before := decodeBody[messagePage](t, resp)
	if len(before.Items) != 2 || before.Items[0].ID != sent[1].ID || before.Items[1].ID != sent[2].ID {
		t.Fatalf("before = %+v", before.Items)
	}
	if before.Page.Next == nil || before.Page.Prev == nil {
		t.Fatalf("before page = %+v", before.Page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?limit=2&after="+*before.Page.Next, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("after status = %d", resp.StatusCode)
	}
	after := decodeBody[messagePage](t, resp)
	if len(after.Items) != 2 || after.Items[0].ID != sent[3].ID {
		t.Fatalf("after = %+v", after.Items)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?limit=3&around="+encodeMessageCursor(channelID, sent[2].ID), nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("around status = %d", resp.StatusCode)
	}
	around := decodeBody[messagePage](t, resp)
	if len(around.Items) != 3 {
		t.Fatalf("around = %+v", around.Items)
	}
	found := false
	for _, message := range around.Items {
		if message.ID == sent[2].ID {
			found = true
		}
	}
	if !found {
		t.Fatal("around did not include the cursor message")
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?before="+encodeMessageCursor(channelID, sent[2].ID)+"&after="+encodeMessageCursor(channelID, sent[2].ID), nil, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("multiple selectors status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_request" {
		t.Errorf("multiple selectors code = %q", body.Error.Code)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?before=not-a-cursor", nil, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("bad cursor status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_cursor" {
		t.Errorf("bad cursor code = %q", body.Error.Code)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages?before="+encodeMessageCursor(otherChannel.ID, sent[2].ID), nil, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("cross-channel cursor status = %d", resp.StatusCode)
	}
}

func TestMessageHTTPMentionsEmbedsSlowmodeAndReply(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)
	_, member := registerAs(t, env, "member")

	message := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "hello @member and @everyone",
		"nonce":   "nonce-http-mention-01",
	}), fiber.StatusCreated)
	if len(message.Mentions) != 1 || message.Mentions[0].ID != member.User.ID {
		t.Fatalf("mentions = %+v", message.Mentions)
	}
	if !message.MentionEveryone {
		t.Fatal("owner @everyone was not honored")
	}

	plain := decodeMessage(t, sendMessageHTTP(t, env, member.AccessToken, channelID, map[string]any{
		"content": "hello @everyone",
		"nonce":   "nonce-http-mention-02",
	}), fiber.StatusCreated)
	if plain.MentionEveryone {
		t.Fatal("member @everyone was honored")
	}

	title := "excited"
	rating := "pg"
	gif := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "gif",
		"nonce":   "nonce-http-embed-0001",
		"embeds": []map[string]any{{
			"type":        "gif",
			"provider":    "klipy",
			"provider_id": "test-only-gif-0001",
			"url":         "https://static2.klipy.example.test/full/a.gif",
			"preview_url": "https://static2.klipy.example.test/preview/a.webp",
			"width":       480,
			"height":      270,
			"title":       title,
			"rating":      rating,
		}},
	}), fiber.StatusCreated)
	var embeds []any
	if err := json.Unmarshal(gif.Embeds, &embeds); err != nil || len(embeds) != 1 {
		t.Fatalf("embeds = %s, %v", gif.Embeds, err)
	}

	resp := sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "bad gif",
		"nonce":   "nonce-http-embed-0002",
		"embeds":  []map[string]any{{"type": "gif", "url": "http://example.test/a.gif"}},
	})
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("insecure embed status = %d", resp.StatusCode)
	}

	replyTo := "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	reply := decodeMessage(t, sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content":  "reply",
		"nonce":    "nonce-http-reply-0001",
		"reply_to": replyTo,
	}), fiber.StatusCreated)
	if reply.ReplyTo == nil || *reply.ReplyTo != replyTo {
		t.Fatalf("reply_to = %v", reply.ReplyTo)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/channels/"+channelID, map[string]any{
		"slowmode_seconds": 60,
	}, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("slowmode patch status = %d", resp.StatusCode)
	}
	resp = sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "slow down",
		"nonce":   "nonce-http-slow-0001",
	})
	if resp.StatusCode != fiber.StatusTooManyRequests {
		t.Fatalf("slowmode status = %d", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Error("Retry-After is missing")
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "rate_limited" {
		t.Errorf("slowmode code = %q", body.Error.Code)
	}
	details, ok := body.Error.Details.(map[string]any)
	if !ok || details["retry_after"] == nil {
		t.Errorf("slowmode details = %#v", body.Error.Details)
	}
}

func TestMessageHTTPAuthRequired(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)

	resp := requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages", nil, "")
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "POST", "/api/v1/channels/"+channelID+"/messages", map[string]string{
		"content": "hi", "nonce": "nonce-http-auth-0001",
	}, "")
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("post status = %d", resp.StatusCode)
	}
}
