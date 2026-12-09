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

package lua

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv(WorkerEnv) == "1" {
		os.Exit(RunWorker(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

type sentMessage struct {
	ScriptID  string
	ChannelID string
	Content   string
	ReplyTo   *string
}

type fakeHandler struct {
	mu       sync.Mutex
	sent     []sentMessage
	members  map[string]any
	storage  map[string]string
	commands map[string]string
}

func newFakeHandler() *fakeHandler {
	return &fakeHandler{
		members:  map[string]any{"usr_test": map[string]any{"user_id": "usr_test", "display_name": "Test"}},
		storage:  map[string]string{},
		commands: map[string]string{},
	}
}

func (h *fakeHandler) SendMessage(_ context.Context, scriptID, channelID, content string, replyTo *string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent = append(h.sent, sentMessage{
		ScriptID:  scriptID,
		ChannelID: channelID,
		Content:   content,
		ReplyTo:   replyTo,
	})
	return "msg_reply", nil
}

func (h *fakeHandler) GetMember(_ context.Context, _, userID string) (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.members[userID], nil
}

func (h *fakeHandler) SetStorage(_ context.Context, _, key, value string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.storage[key] = value
	return nil
}

func (h *fakeHandler) RegisterCommand(_ context.Context, _, name, description string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commands[name] = description
	return nil
}

func testRunner(t *testing.T) *Runner {
	t.Helper()
	runner := NewRunner(os.Args[0])
	runner.SetEnv([]string{WorkerEnv + "=1"})
	return runner
}

func testScript(source string, capabilities ...string) Script {
	return Script{
		ID:           "scr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Name:         "test",
		Source:       source,
		OwnerID:      "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Capabilities: capabilities,
		Enabled:      true,
	}
}

func testConfig() Config {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Timeout = time.Second
	cfg.MemoryMB = 64
	return cfg
}

func TestSandboxHidesForbiddenAPIs(t *testing.T) {
	source := `
local forbidden = {
  "os", "io", "package", "debug", "require", "dofile", "loadfile",
  "load", "loadstring", "getfenv", "setfenv", "collectgarbage",
  "coroutine", "channel", "module", "newproxy"
}
for _, name in ipairs(forbidden) do
  assert(_G[name] == nil, name .. " is exposed")
end
assert(type(huginn) == "table")
assert(type(huginn.send_message) == "function")
assert(type(huginn.storage_get) == "function")
`
	result, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript(source),
		Handler: newFakeHandler(),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Hooks) != 0 {
		t.Fatalf("hooks = %v", result.Hooks)
	}
}

func TestSandboxLoadDiscoversHooksAndCommands(t *testing.T) {
	source := `
function on_message(message) end
function on_member_join(member) end
function on_member_leave(member) end
function on_voice_state(state) end
function on_command(command) end
huginn.register_command("ping", "Reply with pong")
`
	handler := newFakeHandler()
	result, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript(source, CapabilityMessagesRead),
		Handler: handler,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := map[string]bool{
		HookMessage: true, HookMemberJoin: true, HookMemberLeave: true,
		HookVoiceState: true, HookCommand: true,
	}
	if len(result.Hooks) != len(want) {
		t.Fatalf("hooks = %v", result.Hooks)
	}
	for _, hook := range result.Hooks {
		if !want[hook] {
			t.Fatalf("unexpected hook %q", hook)
		}
	}
	if handler.commands["ping"] != "Reply with pong" {
		t.Fatalf("commands = %v", handler.commands)
	}
}

func TestSandboxMessageHookSendsAndLogs(t *testing.T) {
	source := `
function on_message(message)
  huginn.log("info", "saw " .. message.content)
  local id, err = huginn.send_message(message.channel_id, "pong")
  assert(err == nil, tostring(err))
  assert(id == "msg_reply", tostring(id))
end
`
	handler := newFakeHandler()
	result, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script: testScript(source, CapabilityMessagesRead, CapabilityMessagesSend),
		Hook:   HookMessage,
		Event: MessageEvent{
			ID:        "msg_in",
			ChannelID: "chn_test",
			AuthorID:  "usr_author",
			Content:   "ping",
		},
		Handler: handler,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Logs) != 1 || result.Logs[0].Message != "saw ping" {
		t.Fatalf("logs = %+v", result.Logs)
	}
	if len(handler.sent) != 1 {
		t.Fatalf("sent = %+v", handler.sent)
	}
	if handler.sent[0].ChannelID != "chn_test" || handler.sent[0].Content != "pong" {
		t.Fatalf("sent = %+v", handler.sent[0])
	}
	if handler.sent[0].ReplyTo != nil {
		t.Fatalf("reply_to = %v", handler.sent[0].ReplyTo)
	}
}

func TestSandboxReplySetsParent(t *testing.T) {
	source := `
function on_message(message)
  local id, err = huginn.reply(message, "reply")
  assert(err == nil, tostring(err))
  assert(id == "msg_reply")
end
`
	handler := newFakeHandler()
	_, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script: testScript(source, CapabilityMessagesRead, CapabilityMessagesSend),
		Hook:   HookMessage,
		Event: MessageEvent{
			ID:        "msg_parent",
			ChannelID: "chn_test",
			Content:   "hello",
		},
		Handler: handler,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(handler.sent) != 1 || handler.sent[0].ReplyTo == nil || *handler.sent[0].ReplyTo != "msg_parent" {
		t.Fatalf("sent = %+v", handler.sent)
	}
}

func TestSandboxCommandHook(t *testing.T) {
	source := `
huginn.register_command("ping", "Ping")
function on_command(command)
  huginn.log("info", command.name .. ":" .. command.args)
end
`
	handler := newFakeHandler()
	runner := testRunner(t)
	cfg := testConfig()
	script := testScript(source, CapabilityMessagesRead)
	if _, err := runner.Run(context.Background(), cfg, RunRequest{
		Script: script, Handler: handler,
	}); err != nil {
		t.Fatalf("load: %v", err)
	}
	result, err := runner.Run(context.Background(), cfg, RunRequest{
		Script: script,
		Hook:   HookCommand,
		Event: map[string]any{
			"name": "ping",
			"args": "hello",
			"message": map[string]any{
				"id": "msg_in", "channel_id": "chn_test", "content": "!ping hello",
			},
		},
		Handler: handler,
	})
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if len(result.Logs) != 1 || result.Logs[0].Message != "ping:hello" {
		t.Fatalf("logs = %+v", result.Logs)
	}
}

func TestSandboxCapabilityDenied(t *testing.T) {
	source := `
function on_message(message)
  local id, err = huginn.send_message(message.channel_id, "nope")
  assert(id == nil)
  assert(err ~= nil)
end
`
	handler := newFakeHandler()
	_, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript(source, CapabilityMessagesRead),
		Hook:    HookMessage,
		Event:   MessageEvent{ChannelID: "chn_test"},
		Handler: handler,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(handler.sent) != 0 {
		t.Fatalf("sent = %+v", handler.sent)
	}
}

func TestSandboxStorage(t *testing.T) {
	source := `
function on_message(message)
  assert(huginn.storage_get("existing") == "value")
  local ok, err = huginn.storage_set("counter", "42")
  assert(err == nil, tostring(err))
  assert(ok == true)
end
`
	handler := newFakeHandler()
	_, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript(source, CapabilityMessagesRead, CapabilityStorage),
		Hook:    HookMessage,
		Event:   MessageEvent{ChannelID: "chn_test"},
		Storage: map[string]string{"existing": "value"},
		Handler: handler,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if handler.storage["counter"] != "42" {
		t.Fatalf("storage = %v", handler.storage)
	}
}

func TestSandboxStorageQuota(t *testing.T) {
	source := `
function on_message(message)
  local ok, err = huginn.storage_set("one", string.rep("x", 900))
  assert(err == nil, tostring(err))
  local second, secondErr = huginn.storage_set("two", string.rep("x", 200))
  assert(second == nil)
  assert(secondErr ~= nil)
end
`
	cfg := testConfig()
	cfg.StorageBytes = 1024
	result, err := testRunner(t).Run(context.Background(), cfg, RunRequest{
		Script:  testScript(source, CapabilityMessagesRead, CapabilityStorage),
		Hook:    HookMessage,
		Event:   MessageEvent{ChannelID: "chn_test"},
		Storage: map[string]string{"one": ""},
		Handler: newFakeHandler(),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	_ = result
}

func TestSandboxDryRunBlocksMessages(t *testing.T) {
	source := `
function on_message(message)
  local id, err = huginn.send_message(message.channel_id, "nope")
  assert(id == nil)
  assert(err ~= nil)
end
`
	_, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript(source, CapabilityMessagesRead, CapabilityMessagesSend),
		Hook:    HookMessage,
		Event:   MessageEvent{ChannelID: "chn_test"},
		DryRun:  true,
		Handler: newFakeHandler(),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestSandboxSyntaxError(t *testing.T) {
	_, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript("function broken("),
		Handler: newFakeHandler(),
	})
	var scriptErr *ScriptError
	if !errors.As(err, &scriptErr) {
		t.Fatalf("error = %v, want ScriptError", err)
	}
}

func TestSandboxInfiniteLoopTimesOut(t *testing.T) {
	cfg := testConfig()
	cfg.Timeout = 100 * time.Millisecond
	start := time.Now()
	_, err := testRunner(t).Run(context.Background(), cfg, RunRequest{
		Script:  testScript("while true do end"),
		Handler: newFakeHandler(),
	})
	var scriptErr *ScriptError
	if !errors.As(err, &scriptErr) {
		t.Fatalf("error = %v, want ScriptError", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

func TestSandboxMemoryLimit(t *testing.T) {
	cfg := testConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MemoryMB = 16
	source := `
local t = {}
local i = 1
while true do
  t[i] = string.rep("x", 4096)
  i = i + 1
end
`
	_, err := testRunner(t).Run(context.Background(), cfg, RunRequest{
		Script:  testScript(source),
		Handler: newFakeHandler(),
	})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("error = %v, want ErrLimit", err)
	}
}

func TestSandboxPrintBecomesLog(t *testing.T) {
	result, err := testRunner(t).Run(context.Background(), testConfig(), RunRequest{
		Script:  testScript(`print("hello", 42)`),
		Handler: newFakeHandler(),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Logs) != 1 || result.Logs[0].Level != "info" || result.Logs[0].Message != "hello\t42" {
		t.Fatalf("logs = %+v", result.Logs)
	}
}
