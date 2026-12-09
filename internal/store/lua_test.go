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

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
)

func createTestScript(t *testing.T, st *Store, ownerID, name string, enabled bool) LuaScript {
	t.Helper()
	scriptID, err := id.New("scr")
	if err != nil {
		t.Fatalf("script id: %v", err)
	}
	script, err := st.CreateLuaScript(context.Background(), LuaScript{
		ID:           scriptID,
		Name:         name,
		Source:       "function on_message(message) end",
		Capabilities: `["messages.read"]`,
		Enabled:      enabled,
		OwnerID:      ownerID,
		CreatedAt:    authTestNow,
		UpdatedAt:    authTestNow,
	})
	if err != nil {
		t.Fatalf("CreateLuaScript: %v", err)
	}
	return script
}

func TestLuaScriptLifecycleAndRevision(t *testing.T) {
	st := openMigratedStore(t)
	owner := registerTestUser(t, st, testPublicKey("lua-owner"), "luaowner")
	ctx := context.Background()

	before, err := st.LuaRevision(ctx)
	if err != nil {
		t.Fatalf("LuaRevision: %v", err)
	}

	script := createTestScript(t, st, owner.ID, "welcome", false)
	afterCreate, err := st.LuaRevision(ctx)
	if err != nil {
		t.Fatalf("LuaRevision after create: %v", err)
	}
	if afterCreate != before+1 {
		t.Fatalf("revision after create = %d, want %d", afterCreate, before+1)
	}

	byName, err := st.LuaScriptByName(ctx, "welcome")
	if err != nil {
		t.Fatalf("LuaScriptByName: %v", err)
	}
	if byName.ID != script.ID || byName.Enabled {
		t.Fatalf("script = %+v", byName)
	}

	if _, err := st.CreateLuaScript(ctx, LuaScript{
		ID:           "scr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Name:         "welcome",
		Source:       "return",
		Capabilities: "[]",
		OwnerID:      owner.ID,
		CreatedAt:    authTestNow,
		UpdatedAt:    authTestNow,
	}); !errors.Is(err, ErrLuaScriptNameTaken) {
		t.Fatalf("duplicate create = %v, want ErrLuaScriptNameTaken", err)
	}

	enabled, err := st.EnabledLuaScripts(ctx)
	if err != nil {
		t.Fatalf("EnabledLuaScripts: %v", err)
	}
	if len(enabled) != 0 {
		t.Fatalf("enabled = %v", enabled)
	}
	if err := st.SetLuaScriptEnabled(ctx, script.ID, true, authTestNow.Add(time.Minute)); err != nil {
		t.Fatalf("SetLuaScriptEnabled: %v", err)
	}
	enabled, err = st.EnabledLuaScripts(ctx)
	if err != nil {
		t.Fatalf("EnabledLuaScripts after enable: %v", err)
	}
	if len(enabled) != 1 || enabled[0].ID != script.ID {
		t.Fatalf("enabled = %+v", enabled)
	}

	afterEnable, err := st.LuaRevision(ctx)
	if err != nil {
		t.Fatalf("LuaRevision after enable: %v", err)
	}
	if afterEnable != afterCreate+1 {
		t.Fatalf("revision after enable = %d, want %d", afterEnable, afterCreate+1)
	}

	firstOwner, err := st.FirstOwner(ctx)
	if err != nil {
		t.Fatalf("FirstOwner: %v", err)
	}
	if firstOwner.ID != owner.ID {
		t.Fatalf("owner = %s, want %s", firstOwner.ID, owner.ID)
	}

	if err := st.DeleteLuaScript(ctx, script.ID); err != nil {
		t.Fatalf("DeleteLuaScript: %v", err)
	}
	if _, err := st.LuaScriptByID(ctx, script.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted script = %v, want ErrNotFound", err)
	}
	if err := st.DeleteLuaScript(ctx, script.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestLuaStorageAndLogs(t *testing.T) {
	st := openMigratedStore(t)
	owner := registerTestUser(t, st, testPublicKey("lua-storage-owner"), "luastorage")
	script := createTestScript(t, st, owner.ID, "storage", true)
	ctx := context.Background()
	now := authTestNow

	if err := st.SetLuaStorage(ctx, script.ID, "count", "1", now); err != nil {
		t.Fatalf("SetLuaStorage: %v", err)
	}
	if err := st.SetLuaStorage(ctx, script.ID, "count", "2", now.Add(time.Second)); err != nil {
		t.Fatalf("SetLuaStorage update: %v", err)
	}
	values, err := st.LuaStorage(ctx, script.ID)
	if err != nil {
		t.Fatalf("LuaStorage: %v", err)
	}
	if len(values) != 1 || values["count"] != "2" {
		t.Fatalf("storage = %v", values)
	}

	for i := 0; i < 3; i++ {
		if err := st.AppendLuaLog(ctx, script.ID, "info", "line", now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatalf("AppendLuaLog: %v", err)
		}
	}
	logs, err := st.ListLuaLogs(ctx, script.ID, 2)
	if err != nil {
		t.Fatalf("ListLuaLogs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("logs = %d, want 2", len(logs))
	}
	if logs[0].CreatedAt.Before(logs[1].CreatedAt) {
		t.Fatal("logs are not newest first")
	}

	if err := st.DeleteLuaScript(ctx, script.ID); err != nil {
		t.Fatalf("DeleteLuaScript: %v", err)
	}
	values, err = st.LuaStorage(ctx, script.ID)
	if err != nil {
		t.Fatalf("LuaStorage after delete: %v", err)
	}
	if len(values) != 0 {
		t.Fatalf("storage after delete = %v", values)
	}
	logs, err = st.ListLuaLogs(ctx, script.ID, 2)
	if err != nil {
		t.Fatalf("ListLuaLogs after delete: %v", err)
	}
	if len(logs) != 0 {
		t.Fatalf("logs after delete = %v", logs)
	}
}
