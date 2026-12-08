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
	"regexp"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

var userIDResponsePattern = regexp.MustCompile(`^usr_[0-9A-HJKMNP-TV-Z]{26}$`)

func TestMemberHTTPListGet(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/members", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	page := decodeBody[memberPage](t, resp)
	if len(page.Items) != 2 {
		t.Fatalf("members = %d, want 2", len(page.Items))
	}
	if page.Items[0].User.ID != owner.User.ID || page.Items[1].User.ID != member.User.ID {
		t.Fatalf("member order = %+v", page.Items)
	}
	if !userIDResponsePattern.MatchString(page.Items[0].User.ID) {
		t.Fatalf("user id = %q", page.Items[0].User.ID)
	}
	if page.Items[0].User.DisplayName != "Test User" || page.Items[1].User.DisplayName != "member" {
		t.Fatalf("display names = %q, %q", page.Items[0].User.DisplayName, page.Items[1].User.DisplayName)
	}
	if page.Items[0].JoinedAt == "" || page.Items[0].Roles == nil || len(page.Items[0].Roles) != 0 {
		t.Fatalf("member = %+v", page.Items[0])
	}
	if page.Items[0].Nickname != nil || page.Items[0].TimeoutUntil != nil {
		t.Fatalf("default member = %+v", page.Items[0])
	}
	if !page.Items[0].IsOwner || page.Items[1].IsOwner {
		t.Fatalf("owner flags = %v, %v", page.Items[0].IsOwner, page.Items[1].IsOwner)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/members/"+member.User.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("get status = %d", resp.StatusCode)
	}
	single := decodeBody[memberResponse](t, resp)
	if single.User.ID != member.User.ID || single.IsOwner {
		t.Fatalf("get member = %+v", single)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/members/bogus", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("malformed id status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/members/usr_01ARZ3NDEKTSV4RRFFQ69G5FAV", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("missing member status = %d", resp.StatusCode)
	}
}

func TestMemberHTTPNicknamePermissions(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	_, other := registerAs(t, env, "other")

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/nest/members/"+member.User.ID, map[string]any{
		"nickname": "  Ace  ",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("self nickname status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	updated := decodeBody[memberResponse](t, resp)
	if updated.Nickname == nil || *updated.Nickname != "Ace" {
		t.Fatalf("nickname = %v", updated.Nickname)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/members/"+other.User.ID, map[string]any{
		"nickname": "Nope",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("other nickname status = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/members/"+other.User.ID, map[string]any{
		"nickname": "OwnerSet",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("owner nickname status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/members/"+member.User.ID, map[string]any{
		"nickname": nil,
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("clear nickname status = %d", resp.StatusCode)
	}
	if cleared := decodeBody[memberResponse](t, resp); cleared.Nickname != nil {
		t.Fatalf("cleared nickname = %v", *cleared.Nickname)
	}

	for _, body := range []map[string]any{
		{},
		{"nickname": ""},
		{"nickname": "   "},
		{"nickname": strings.Repeat("x", 65)},
	} {
		resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/members/"+member.User.ID, body, member.AccessToken)
		if resp.StatusCode != fiber.StatusBadRequest {
			t.Errorf("body %#v status = %d, want 400", body, resp.StatusCode)
		}
	}
}

func TestMemberEventsOverGateway(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	conn, _ := dialGateway(t, env, owner.AccessToken)

	selfData := readGatewayEvent(t, conn, "member.add")
	var self memberResponse
	if err := json.Unmarshal(selfData, &self); err != nil {
		t.Fatalf("decode self member.add: %v", err)
	}
	if self.User.ID != owner.User.ID || !self.IsOwner || self.Nickname != nil {
		t.Fatalf("self member.add = %+v", self)
	}
	if self.Roles == nil || len(self.Roles) != 0 {
		t.Fatalf("self roles = %#v, want []", self.Roles)
	}

	_, member := registerAs(t, env, "member")
	joinedData := readGatewayEvent(t, conn, "member.add")
	var joined memberResponse
	if err := json.Unmarshal(joinedData, &joined); err != nil {
		t.Fatalf("decode joined member.add: %v", err)
	}
	if joined.User.ID != member.User.ID || joined.IsOwner {
		t.Fatalf("joined member.add = %+v", joined)
	}

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/nest/members/"+owner.User.ID, map[string]any{
		"nickname": "Ace",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("nickname status = %d", resp.StatusCode)
	}
	updatedData := readGatewayEvent(t, conn, "member.update")
	var updated memberResponse
	if err := json.Unmarshal(updatedData, &updated); err != nil {
		t.Fatalf("decode member.update: %v", err)
	}
	if updated.User.ID != owner.User.ID || updated.Nickname == nil || *updated.Nickname != "Ace" {
		t.Fatalf("member.update = %+v", updated)
	}
}

func TestMemberHTTPPagination(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	registerAs(t, env, "second")
	registerAs(t, env, "third")

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/members?limit=1", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("first page status = %d", resp.StatusCode)
	}
	first := decodeBody[memberPage](t, resp)
	if len(first.Items) != 1 || first.Page.Next == nil {
		t.Fatalf("first page = %+v", first)
	}
	if first.Items[0].User.ID != owner.User.ID {
		t.Fatalf("first member = %s", first.Items[0].User.ID)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/members?limit=1&cursor="+*first.Page.Next, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("second page status = %d", resp.StatusCode)
	}
	second := decodeBody[memberPage](t, resp)
	if len(second.Items) != 1 || second.Items[0].User.ID == owner.User.ID {
		t.Fatalf("second page = %+v", second)
	}
	if second.Page.Prev == nil || second.Page.Next == nil {
		t.Fatalf("second page cursors = %+v", second.Page)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/members?cursor=bogus", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("bad cursor status = %d", resp.StatusCode)
	}
	if body := decodeBody[errorEnvelope](t, resp); body.Error.Code != "invalid_cursor" {
		t.Fatalf("bad cursor code = %q", body.Error.Code)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/members?limit=101", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("bad limit status = %d", resp.StatusCode)
	}
}
