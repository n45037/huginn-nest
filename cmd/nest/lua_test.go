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

package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/id"
	luart "github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

func newLuaHostTestEnv(t *testing.T) (*luaHost, store.User, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{
		Path:        filepath.Join(t.TempDir(), "nest.db"),
		BusyTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if _, err := st.Migrate(ctx, migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := st.EnsureNest(ctx, "Test Nest", "test"); err != nil {
		t.Fatalf("EnsureNest: %v", err)
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	challenge := "lua-host-challenge-" + strings.Repeat("A", 20)
	if err := st.CreateAuthChallenge(ctx, store.AuthChallenge{
		Challenge: challenge,
		PublicKey: "lua-host-public-key-" + strings.Repeat("B", 20),
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		CreatedAt: now,
		ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	owner, err := st.RegisterUser(ctx, store.NewUser{
		ID:          userID,
		PublicKey:   "lua-host-public-key-" + strings.Repeat("B", 20),
		Username:    "luaowner",
		DisplayName: "Lua Owner",
		Challenge:   challenge,
		NestID:      "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Now:         now,
	})
	if err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}
	community := domain.NewCommunity(st, func() time.Time { return now })
	if _, err := community.EnsureDefaults(ctx); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}
	channels, err := st.ListAllChannels(ctx, "")
	if err != nil {
		t.Fatalf("ListAllChannels: %v", err)
	}
	for _, channel := range channels {
		if channel.Type == "text" {
			host := newLuaHost(community, domain.NewMembers(st, nil), st, permissions.NewResolver(st), nil, nil)
			return host, owner, channel.ID
		}
	}
	t.Fatal("no text channel")
	return nil, store.User{}, ""
}

func TestLuaHostSendsAsOwnerAndHonorsBan(t *testing.T) {
	host, owner, channelID := newLuaHostTestEnv(t)
	ctx := context.Background()
	script := luart.Script{
		ID:           "scr_host_test",
		Name:         "host-test",
		OwnerID:      owner.ID,
		Capabilities: []string{luart.CapabilityMessagesSend, luart.CapabilityMessagesRead},
	}

	messageID, err := host.SendMessage(ctx, script, channelID, "script hello", nil)
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if !strings.HasPrefix(messageID, "msg_") {
		t.Fatalf("message id = %q", messageID)
	}
	page, err := host.community.ListMessages(ctx, channelID, store.MessagesNewest, "", 10, owner.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	found := false
	for _, message := range page.Items {
		if message.ID == messageID {
			found = true
			if message.AuthorID != owner.ID || message.Content != "script hello" {
				t.Fatalf("message = %+v", message)
			}
		}
	}
	if !found {
		t.Fatal("script message not stored")
	}

	allowed, err := host.CanViewChannel(ctx, script, channelID)
	if err != nil || !allowed {
		t.Fatalf("CanViewChannel = %v, %v", allowed, err)
	}

	until := time.Now().UTC().Add(time.Hour)
	if err := host.users.SetUserBannedUntil(ctx, owner.ID, &until, time.Now().UTC()); err != nil {
		t.Fatalf("SetUserBannedUntil: %v", err)
	}
	if _, err := host.SendMessage(ctx, script, channelID, "banned", nil); err == nil {
		t.Fatal("banned owner sent a message")
	}
	allowed, err = host.CanViewChannel(ctx, script, channelID)
	if err != nil || allowed {
		t.Fatalf("CanViewChannel after ban = %v, %v", allowed, err)
	}
}

func TestScriptSendLimiter(t *testing.T) {
	limiter := &scriptSendLimiter{windows: map[string]sendWindow{}}
	for i := 0; i < scriptSendLimitPerMinute; i++ {
		if !limiter.allow("scr_one") {
			t.Fatalf("send %d denied", i)
		}
	}
	if limiter.allow("scr_one") {
		t.Fatal("limiter allowed over the cap")
	}
	if !limiter.allow("scr_two") {
		t.Fatal("limiter is not per-script")
	}
}
