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
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/lua"
)

func TestLuaNotifierReceivesCommittedEvents(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)
	channelID := newMessageChannelHTTP(t, env, owner)

	resp := sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "hello script",
		"nonce":   "nonce-lua-notify-0001",
	})
	message := decodeMessage(t, resp, fiber.StatusCreated)

	env.lua.mu.Lock()
	messages := append([]lua.MessageEvent(nil), env.lua.messages...)
	members := append([]lua.MemberEvent(nil), env.lua.members...)
	env.lua.mu.Unlock()
	if len(messages) != 1 {
		t.Fatalf("messages = %+v", messages)
	}
	public := messages[0]
	if public.ID != message.ID || public.ChannelID != channelID || public.Content != "hello script" {
		t.Fatalf("message event = %+v", public)
	}
	if public.AuthorID != message.Author.ID || public.AuthorName != message.Author.DisplayName {
		t.Fatalf("author = %+v", public)
	}
	if len(members) != 1 || members[0].UserID != message.Author.ID {
		t.Fatalf("member events = %+v", members)
	}

	// A nonce replay is a committed no-op and must not run hooks twice.
	resp = sendMessageHTTP(t, env, owner, channelID, map[string]any{
		"content": "hello script",
		"nonce":   "nonce-lua-notify-0001",
	})
	decodeMessage(t, resp, fiber.StatusOK)
	env.lua.mu.Lock()
	count := len(env.lua.messages)
	env.lua.mu.Unlock()
	if count != 1 {
		t.Fatalf("messages after replay = %d", count)
	}
}

func TestLuaFeatureFlagFollowsRuntime(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := ownerToken(t, env)

	resp := requestJSON(t, env.app, "GET", "/api/v1/nest", nil, owner)
	info := decodeBody[nestInfoResponse](t, resp)
	if !info.Features["lua"] {
		t.Fatalf("features = %v", info.Features)
	}

	env.lua.mu.Lock()
	env.lua.enabled = false
	env.lua.mu.Unlock()
	resp = requestJSON(t, env.app, "GET", "/api/v1/nest", nil, owner)
	info = decodeBody[nestInfoResponse](t, resp)
	if info.Features["lua"] {
		t.Fatalf("features after disable = %v", info.Features)
	}
}
