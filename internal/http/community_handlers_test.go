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
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

type roomPage struct {
	Items []roomResponse `json:"items"`
	Page  pageInfo       `json:"page"`
}

type channelPage struct {
	Items []channelResponse `json:"items"`
	Page  pageInfo          `json:"page"`
}

var (
	roomIDResponsePattern    = regexp.MustCompile(`^rm_[0-9A-HJKMNP-TV-Z]{26}$`)
	channelIDResponsePattern = regexp.MustCompile(`^chn_[0-9A-HJKMNP-TV-Z]{26}$`)
)

func requestJSON(t *testing.T, app *fiber.App, method, path string, body any, token string) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})
	return resp
}

func registerAs(t *testing.T, env *authTestEnv, username string) (ed25519.PrivateKey, tokenPairResponse) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	public := base64.RawURLEncoding.EncodeToString(private.Public().(ed25519.PublicKey))
	challenge := env.challenge(t, public)
	signature := ed25519.Sign(private, []byte("HUGINN-AUTH-V1\n"+env.nestID+"\n"+challenge.Challenge))

	resp := postJSON(t, env.app, "/api/v1/auth/register", map[string]string{
		"public_key": public,
		"challenge":  challenge.Challenge,
		"signature":  base64.RawURLEncoding.EncodeToString(signature),
		"username":   username,
	})
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("register %s status = %d, body = %s", username, resp.StatusCode, readAll(t, resp))
	}
	return private, decodeBody[tokenPairResponse](t, resp)
}

func ownerToken(t *testing.T, env *authTestEnv) string {
	t.Helper()
	pair := env.register(t, "owner")
	return pair.AccessToken
}

func createRoomHTTP(t *testing.T, env *authTestEnv, token, name string, position any) roomResponse {
	t.Helper()
	body := map[string]any{"name": name}
	if position != nil {
		body["position"] = position
	}
	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/rooms", body, token)
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("create room status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	return decodeBody[roomResponse](t, resp)
}

func createChannelHTTP(t *testing.T, env *authTestEnv, token, roomID, channelType, name string) channelResponse {
	t.Helper()
	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/channels", map[string]any{
		"room_id": roomID,
		"type":    channelType,
		"name":    name,
	}, token)
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("create channel status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	return decodeBody[channelResponse](t, resp)
}

func TestRoomHTTPCRUDAndPermissions(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)

	room := createRoomHTTP(t, env, owner, "  General  ", nil)
	if !roomIDResponsePattern.MatchString(room.ID) {
		t.Fatalf("room id = %q", room.ID)
	}
	if room.Name != "General" || room.Position != 0 {
		t.Fatalf("room = %+v", room)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", room.CreatedAt); err != nil {
		t.Fatalf("created_at = %q: %v", room.CreatedAt, err)
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/rooms", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	page := decodeBody[roomPage](t, resp)
	if len(page.Items) != 1 || page.Page.HasMore || page.Page.Next != nil || page.Page.Prev != nil {
		t.Fatalf("page = %+v", page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms/"+room.ID, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("get status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/rooms/"+room.ID, map[string]any{
		"name":     "Renamed",
		"position": 4,
	}, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("patch status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	updated := decodeBody[roomResponse](t, resp)
	if updated.Name != "Renamed" || updated.Position != 4 {
		t.Fatalf("updated room = %+v", updated)
	}

	_, member := registerAs(t, env, "member")

	resp = requestJSON(t, env.app, "POST", "/api/v1/nest/rooms", map[string]string{"name": "Nope"}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member create status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "forbidden" {
		t.Errorf("member create code = %q", body.Error.Code)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("member list status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/rooms/"+room.ID, nil, owner)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms/"+room.ID, nil, owner)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("get deleted status = %d", resp.StatusCode)
	}
}

func TestRoomHTTPValidationAndConflict(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)

	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/rooms", map[string]string{"name": " "}, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("empty name status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_request" {
		t.Errorf("empty name code = %q", body.Error.Code)
	}
	details, ok := body.Error.Details.(map[string]any)
	if !ok || details["field"] != "name" {
		t.Errorf("details = %#v", body.Error.Details)
	}

	room := createRoomHTTP(t, env, owner, "General", nil)
	createChannelHTTP(t, env, owner, room.ID, "text", "general")

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/rooms/"+room.ID, nil, owner)
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("conflict status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "conflict" {
		t.Errorf("conflict code = %q", body.Error.Code)
	}
	details, ok = body.Error.Details.(map[string]any)
	if !ok || details["resource"] != "room" || details["id"] != room.ID {
		t.Errorf("conflict details = %#v", body.Error.Details)
	}

	resp = requestJSON(t, env.app, "POST", "/api/v1/nest/rooms", map[string]any{"name": "Bad", "position": 1001}, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("bad position status = %d", resp.StatusCode)
	}
}

func TestChannelHTTPCRUDAndPermissions(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	room := createRoomHTTP(t, env, owner, "General", nil)

	topic := "Say hello."
	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/channels", map[string]any{
		"room_id": room.ID,
		"type":    "text",
		"name":    "general",
		"topic":   topic,
	}, owner)
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("create text status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	text := decodeBody[channelResponse](t, resp)
	if !channelIDResponsePattern.MatchString(text.ID) || text.Topic == nil || *text.Topic != topic ||
		text.Position != 0 || text.NSFW || text.SlowmodeSeconds != 0 {
		t.Fatalf("text channel = %+v", text)
	}

	voice := createChannelHTTP(t, env, owner, room.ID, "voice", "General")
	if voice.Position != 1 || voice.Topic != nil {
		t.Fatalf("voice channel = %+v", voice)
	}

	resp = requestJSON(t, env.app, "POST", "/api/v1/nest/channels", map[string]any{
		"room_id": room.ID,
		"type":    "forum",
		"name":    "Nope",
	}, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("unsupported type status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "POST", "/api/v1/nest/channels", map[string]any{
		"room_id": "rm_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		"type":    "text",
		"name":    "missing",
	}, owner)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("missing room status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	page := decodeBody[channelPage](t, resp)
	if len(page.Items) != 2 {
		t.Fatalf("channels = %+v", page.Items)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels?room_id="+room.ID, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("filtered list status = %d", resp.StatusCode)
	}
	filtered := decodeBody[channelPage](t, resp)
	if len(filtered.Items) != 2 {
		t.Fatalf("filtered channels = %+v", filtered.Items)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/channels/"+text.ID, map[string]any{
		"topic":            nil,
		"nsfw":             true,
		"slowmode_seconds": 30,
	}, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("patch status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	updated := decodeBody[channelResponse](t, resp)
	if updated.Topic != nil || !updated.NSFW || updated.SlowmodeSeconds != 30 {
		t.Fatalf("updated channel = %+v", updated)
	}

	_, member := registerAs(t, env, "member")
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/channels/"+text.ID, map[string]any{
		"name": "hijack",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member patch status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels/"+text.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("member get status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/channels/"+text.ID, nil, owner)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("delete channel status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels/"+text.ID, nil, owner)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("deleted channel status = %d", resp.StatusCode)
	}
}

func TestCommunityPaginationHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)

	for _, name := range []string{"A", "B", "C"} {
		createRoomHTTP(t, env, owner, name, nil)
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/rooms?limit=1", nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("first page status = %d", resp.StatusCode)
	}
	first := decodeBody[roomPage](t, resp)
	if len(first.Items) != 1 || first.Items[0].Name != "A" {
		t.Fatalf("first page = %+v", first)
	}
	if first.Page.Next == nil || first.Page.Prev != nil || !first.Page.HasMore {
		t.Fatalf("first page info = %+v", first.Page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms?limit=1&cursor="+*first.Page.Next, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("second page status = %d", resp.StatusCode)
	}
	second := decodeBody[roomPage](t, resp)
	if len(second.Items) != 1 || second.Items[0].Name != "B" {
		t.Fatalf("second page = %+v", second)
	}
	if second.Page.Next == nil || second.Page.Prev == nil || !second.Page.HasMore {
		t.Fatalf("second page info = %+v", second.Page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms?limit=1&cursor="+*second.Page.Next, nil, owner)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("third page status = %d", resp.StatusCode)
	}
	third := decodeBody[roomPage](t, resp)
	if len(third.Items) != 1 || third.Items[0].Name != "C" {
		t.Fatalf("third page = %+v", third)
	}
	if third.Page.Next != nil || third.Page.Prev == nil || !third.Page.HasMore {
		t.Fatalf("third page info = %+v", third.Page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms?cursor=not-a-cursor", nil, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("bad cursor status = %d", resp.StatusCode)
	}
	body := decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_cursor" {
		t.Errorf("bad cursor code = %q", body.Error.Code)
	}

	// A rooms cursor is not valid for the channels endpoint.
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels?cursor="+*first.Page.Next, nil, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("cross-scope cursor status = %d", resp.StatusCode)
	}
	body = decodeBody[errorEnvelope](t, resp)
	if body.Error.Code != "invalid_cursor" {
		t.Errorf("cross-scope cursor code = %q", body.Error.Code)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/rooms?limit=0", nil, owner)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("limit zero status = %d", resp.StatusCode)
	}
}

func TestCommunityAuthRequired(t *testing.T) {
	env := newAuthTestEnv(t, true)

	for _, tt := range []struct {
		method string
		path   string
		body   any
	}{
		{method: "GET", path: "/api/v1/nest/rooms"},
		{method: "POST", path: "/api/v1/nest/rooms", body: map[string]string{"name": "Nope"}},
		{method: "GET", path: "/api/v1/nest/channels"},
		{method: "POST", path: "/api/v1/nest/channels", body: map[string]string{
			"room_id": "rm_01ARZ3NDEKTSV4RRFFQ69G5FAV", "type": "text", "name": "Nope",
		}},
	} {
		resp := requestJSON(t, env.app, tt.method, tt.path, tt.body, "")
		if resp.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("%s %s status = %d", tt.method, tt.path, resp.StatusCode)
		}
	}
}
