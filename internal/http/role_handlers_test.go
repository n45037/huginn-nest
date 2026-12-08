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
	"reflect"
	"regexp"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/store"
)

var roleIDResponsePattern = regexp.MustCompile(`^role_[0-9A-HJKMNP-TV-Z]{26}$`)

func createRoleHTTP(t *testing.T, env *authTestEnv, token string, body map[string]any) roleResponse {
	t.Helper()
	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/roles", body, token)
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("create role status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	return decodeBody[roleResponse](t, resp)
}

func TestRoleHTTPCRUDAndEvents(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	conn, _ := dialGateway(t, env, owner.AccessToken)

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/roles", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	list := decodeBody[rolePage](t, resp)
	if len(list.Items) != 1 {
		t.Fatalf("roles = %d, want 1", len(list.Items))
	}
	if !list.Items[0].IsDefault || list.Items[0].Name != "@everyone" || list.Items[0].Permissions != "3" {
		t.Fatalf("default role = %+v", list.Items[0])
	}
	if list.Items[0].Color != nil || list.Items[0].Position != 0 {
		t.Fatalf("default role fields = %+v", list.Items[0])
	}

	created := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "  Moderator  ",
		"color":       "#AABBCC",
		"permissions": "16",
		"position":    10,
		"hoist":       true,
		"mentionable": true,
	})
	if !roleIDResponsePattern.MatchString(created.ID) {
		t.Fatalf("role id = %q", created.ID)
	}
	if created.Name != "Moderator" || created.Color == nil || *created.Color != "#aabbcc" {
		t.Fatalf("created role = %+v", created)
	}
	if created.Permissions != "16" || created.Position != 10 || !created.Hoist ||
		!created.Mentionable || created.IsDefault {
		t.Fatalf("created role fields = %+v", created)
	}
	if created.CreatedAt == "" {
		t.Fatal("created_at is empty")
	}

	eventData := readGatewayEvent(t, conn, "role.create")
	var eventRole roleResponse
	if err := json.Unmarshal(eventData, &eventRole); err != nil {
		t.Fatalf("decode role.create: %v", err)
	}
	if !reflect.DeepEqual(eventRole, created) {
		t.Fatalf("role.create = %+v, want %+v", eventRole, created)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/roles", nil, owner.AccessToken)
	list = decodeBody[rolePage](t, resp)
	if len(list.Items) != 2 || list.Items[0].ID != created.ID {
		t.Fatalf("role list = %+v", list.Items)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+created.ID, map[string]any{
		"name":        "Renamed",
		"permissions": "18",
		"color":       nil,
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("patch status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	updated := decodeBody[roleResponse](t, resp)
	if updated.Name != "Renamed" || updated.Permissions != "18" || updated.Color != nil {
		t.Fatalf("updated role = %+v", updated)
	}
	eventData = readGatewayEvent(t, conn, "role.update")
	var eventUpdated roleResponse
	if err := json.Unmarshal(eventData, &eventUpdated); err != nil {
		t.Fatalf("decode role.update: %v", err)
	}
	if !reflect.DeepEqual(eventUpdated, updated) {
		t.Fatalf("role.update = %+v, want %+v", eventUpdated, updated)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/roles/"+created.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("get status = %d", resp.StatusCode)
	}
	if single := decodeBody[roleResponse](t, resp); !reflect.DeepEqual(single, updated) {
		t.Fatalf("get role = %+v, want %+v", single, updated)
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/roles/"+created.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	eventData = readGatewayEvent(t, conn, "role.delete")
	var deleted struct {
		RoleID string `json:"role_id"`
	}
	if err := json.Unmarshal(eventData, &deleted); err != nil {
		t.Fatalf("decode role.delete: %v", err)
	}
	if deleted.RoleID != created.ID {
		t.Fatalf("role.delete = %+v", deleted)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/roles/"+created.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("get deleted status = %d", resp.StatusCode)
	}
}

func TestRoleHTTPDefaultProtections(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")

	resp := requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+store.DefaultRoleID, map[string]any{
		"permissions": "7",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("default permissions status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	updated := decodeBody[roleResponse](t, resp)
	if updated.Permissions != "7" || !updated.IsDefault {
		t.Fatalf("default role = %+v", updated)
	}

	for _, body := range []map[string]any{
		{"name": "everyone"},
		{"position": 5},
	} {
		resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+updated.ID, body, owner.AccessToken)
		if resp.StatusCode != fiber.StatusConflict {
			t.Errorf("patch default %#v status = %d, want 409", body, resp.StatusCode)
		}
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/roles/"+updated.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("delete default status = %d, want 409", resp.StatusCode)
	}
}

func TestRoleHTTPPermissionsAndHierarchy(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")

	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/roles", map[string]any{
		"name": "Nope",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member create status = %d, want 403", resp.StatusCode)
	}

	manager := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "Manager",
		"permissions": "16",
		"position":    5,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, manager.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}

	allowed := createRoleHTTP(t, env, member.AccessToken, map[string]any{
		"name":     "Below",
		"position": 4,
	})
	if allowed.Position != 4 {
		t.Fatalf("allowed role = %+v", allowed)
	}
	resp = requestJSON(t, env.app, "POST", "/api/v1/nest/roles", map[string]any{
		"name":     "AtHighest",
		"position": 5,
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("create at highest status = %d, want 403", resp.StatusCode)
	}

	top := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":     "Top",
		"position": 10,
	})
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+top.ID, map[string]any{
		"hoist": true,
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member patch top status = %d, want 403", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/nest/roles/"+top.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member delete top status = %d, want 403", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+allowed.ID, map[string]any{
		"hoist": true,
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("member patch below status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
}

func TestRoleHTTPPermissionsValidation(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")

	for _, permissions := range []string{"01", "-1", "18446744073709551616", "1.5"} {
		resp := requestJSON(t, env.app, "POST", "/api/v1/nest/roles", map[string]any{
			"name":        "Bad",
			"permissions": permissions,
		}, owner.AccessToken)
		if resp.StatusCode != fiber.StatusBadRequest {
			t.Errorf("permissions %q status = %d, want 400", permissions, resp.StatusCode)
		}
	}
	resp := requestJSON(t, env.app, "POST", "/api/v1/nest/roles", map[string]any{
		"name":        "Bad",
		"permissions": nil,
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Errorf("null permissions status = %d, want 400", resp.StatusCode)
	}

	for _, body := range []map[string]any{
		{"name": "", "position": 1},
		{"name": "Bad", "color": "red"},
		{"name": "Bad", "position": 1001},
	} {
		resp = requestJSON(t, env.app, "POST", "/api/v1/nest/roles", body, owner.AccessToken)
		if resp.StatusCode != fiber.StatusBadRequest {
			t.Errorf("body %#v status = %d, want 400", body, resp.StatusCode)
		}
	}

	resp = requestJSON(t, env.app, "POST", "/api/v1/nest/roles", map[string]any{
		"name":        "Max",
		"permissions": "18446744073709551615",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("max permissions status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	if maxRole := decodeBody[roleResponse](t, resp); maxRole.Permissions != "18446744073709551615" {
		t.Fatalf("max permissions = %q", maxRole.Permissions)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+store.DefaultRoleID, map[string]any{}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("empty patch status = %d, want 400", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/roles/bogus", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("malformed role id status = %d, want 400", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/roles/role_01BX5ZZKBKACTAV9WEVGEMMVRY", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("missing role status = %d, want 404", resp.StatusCode)
	}
}

func TestRoleHTTPPagination(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	for i, name := range []string{"One", "Two", "Three"} {
		createRoleHTTP(t, env, owner.AccessToken, map[string]any{
			"name":     name,
			"position": i + 1,
		})
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/roles?limit=1", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("page status = %d", resp.StatusCode)
	}
	first := decodeBody[rolePage](t, resp)
	if len(first.Items) != 1 || first.Items[0].Name != "Three" || first.Page.Next == nil {
		t.Fatalf("first page = %+v", first)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/roles?limit=1&cursor="+*first.Page.Next, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("second page status = %d", resp.StatusCode)
	}
	second := decodeBody[rolePage](t, resp)
	if len(second.Items) != 1 || second.Items[0].Name != "Two" || second.Page.Prev == nil {
		t.Fatalf("second page = %+v", second)
	}
}
