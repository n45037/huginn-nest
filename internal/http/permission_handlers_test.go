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
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/permissions"
)

func TestHiddenChannelVisibility(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)

	role := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "Hidden",
		"permissions": "0",
		"position":    10,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, role.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	if err := env.store.SetChannelRoleOverwrite(context.Background(), channelID, role.ID,
		0, uint64(permissions.ViewChannel)); err != nil {
		t.Fatalf("SetChannelRoleOverwrite: %v", err)
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/channels", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("member list status = %d", resp.StatusCode)
	}
	page := decodeBody[channelPage](t, resp)
	if len(page.Items) != 0 {
		t.Fatalf("hidden channel leaked in list: %+v", page.Items)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels/"+channelID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden channel get status = %d, want 404", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden message list status = %d, want 404", resp.StatusCode)
	}
	resp = sendMessageHTTP(t, env, member.AccessToken, channelID, map[string]any{
		"content": "hidden",
		"nonce":   "nonce-hidden-0001",
	})
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden send status = %d, want 404", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels", nil, owner.AccessToken)
	ownerPage := decodeBody[channelPage](t, resp)
	if len(ownerPage.Items) != 1 || ownerPage.Items[0].ID != channelID {
		t.Fatalf("owner list = %+v", ownerPage.Items)
	}

	if err := env.store.DeleteChannelRoleOverwrite(context.Background(), channelID, role.ID); err != nil {
		t.Fatalf("DeleteChannelRoleOverwrite: %v", err)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest/channels/"+channelID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("visible channel get status = %d", resp.StatusCode)
	}
}

func TestChannelSendAndManagePermissions(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)

	muted := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "Muted",
		"permissions": "0",
		"position":    10,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, muted.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	if err := env.store.SetChannelRoleOverwrite(context.Background(), channelID, muted.ID,
		uint64(permissions.ViewChannel), uint64(permissions.SendMessages)); err != nil {
		t.Fatalf("SetChannelRoleOverwrite: %v", err)
	}

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest/channels/"+channelID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("visible channel status = %d", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages", nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("visible message list status = %d", resp.StatusCode)
	}
	resp = sendMessageHTTP(t, env, member.AccessToken, channelID, map[string]any{
		"content": "no send",
		"nonce":   "nonce-no-send-0001",
	})
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("muted send status = %d, want 403", resp.StatusCode)
	}

	ownerMessage := sendMessageHTTP(t, env, owner.AccessToken, channelID, map[string]any{
		"content": "owner message",
		"nonce":   "nonce-owner-manage-0001",
	})
	message := decodeMessage(t, ownerMessage, fiber.StatusCreated)

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channelID+"/messages/"+message.ID, map[string]any{
		"content": "member edit",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member edit without MANAGE_MESSAGES status = %d, want 403", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("member delete without MANAGE_MESSAGES status = %d, want 403", resp.StatusCode)
	}

	moderator := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "Moderator",
		"permissions": "4",
		"position":    20,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, moderator.ID); err != nil {
		t.Fatalf("AddMemberRole moderator: %v", err)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channelID+"/messages/"+message.ID, map[string]any{
		"content": "moderated edit",
	}, member.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("moderator edit status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, member.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("moderator delete status = %d", resp.StatusCode)
	}
}

func TestMentionEveryonePermission(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)

	resp := sendMessageHTTP(t, env, member.AccessToken, channelID, map[string]any{
		"content": "@everyone hello",
		"nonce":   "nonce-mention-0001",
	})
	plain := decodeMessage(t, resp, fiber.StatusCreated)
	if plain.MentionEveryone {
		t.Fatal("member without MENTION_EVERYONE got the mention flag")
	}

	announcer := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "Announcer",
		"permissions": "1024",
		"position":    10,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, announcer.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	resp = sendMessageHTTP(t, env, member.AccessToken, channelID, map[string]any{
		"content": "@everyone now",
		"nonce":   "nonce-mention-0002",
	})
	mentioned := decodeMessage(t, resp, fiber.StatusCreated)
	if !mentioned.MentionEveryone {
		t.Fatal("member with MENTION_EVERYONE did not get the mention flag")
	}
}
