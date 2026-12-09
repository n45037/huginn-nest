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
	"sync"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

type storedLog struct {
	ScriptID string
	Level    string
	Message  string
}

type fakeStore struct {
	mu       sync.Mutex
	revision int64
	scripts  []store.LuaScript
	storage  map[string]map[string]string
	logs     []storedLog
}

func newFakeStore(scripts ...store.LuaScript) *fakeStore {
	return &fakeStore{
		revision: 1,
		scripts:  scripts,
		storage:  map[string]map[string]string{},
	}
}

func (s *fakeStore) EnabledLuaScripts(context.Context) ([]store.LuaScript, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]store.LuaScript(nil), s.scripts...), nil
}

func (s *fakeStore) LuaRevision(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision, nil
}

func (s *fakeStore) LuaStorage(_ context.Context, scriptID string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := s.storage[scriptID]
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result, nil
}

func (s *fakeStore) SetLuaStorage(_ context.Context, scriptID, key, value string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.storage[scriptID] == nil {
		s.storage[scriptID] = map[string]string{}
	}
	s.storage[scriptID][key] = value
	return nil
}

func (s *fakeStore) AppendLuaLog(_ context.Context, scriptID, level, message string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, storedLog{ScriptID: scriptID, Level: level, Message: message})
	return nil
}

func (s *fakeStore) setScripts(scripts ...store.LuaScript) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts = scripts
	s.revision++
}

func (s *fakeStore) storedLogs() []storedLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]storedLog(nil), s.logs...)
}

type fakeExecutor struct {
	mu         sync.Mutex
	runs       []RunRequest
	loadHooks  map[string][]string
	loadCmds   map[string][]string
	hookResult RunResult
	hookErr    error
	hookFunc   func(req RunRequest) (RunResult, error)
}

func newFakeExecutor() *fakeExecutor {
	return &fakeExecutor{
		loadHooks: map[string][]string{},
		loadCmds:  map[string][]string{},
	}
}

func (e *fakeExecutor) Run(_ context.Context, _ Config, req RunRequest) (RunResult, error) {
	e.mu.Lock()
	e.runs = append(e.runs, req)
	commands := e.loadCmds[req.Script.Name]
	hooks := e.loadHooks[req.Script.Name]
	hookFunc := e.hookFunc
	hookResult := e.hookResult
	hookErr := e.hookErr
	e.mu.Unlock()

	if req.Hook == "" {
		logs := make([]LogLine, 0)
		for _, command := range commands {
			if req.Handler == nil {
				continue
			}
			if err := req.Handler.RegisterCommand(context.Background(), req.Script.ID, command, ""); err != nil {
				logs = append(logs, LogLine{Level: "error", Message: err.Error()})
			}
		}
		return RunResult{Hooks: hooks, Logs: logs}, nil
	}
	if hookFunc != nil {
		return hookFunc(req)
	}
	return hookResult, hookErr
}

func (e *fakeExecutor) recordedRuns() []RunRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]RunRequest(nil), e.runs...)
}

type allowAllHost struct{}

type denyHost struct {
	allowAllHost
}

func (denyHost) CanViewChannel(context.Context, Script, string) (bool, error) {
	return false, nil
}

func (allowAllHost) SendMessage(context.Context, Script, string, string, *string) (string, error) {
	return "msg_test", nil
}

func (allowAllHost) GetMember(context.Context, string) (any, error) {
	return nil, nil
}

func (allowAllHost) CanViewChannel(context.Context, Script, string) (bool, error) {
	return true, nil
}

func runtimeScript(name string, capabilities ...string) store.LuaScript {
	return store.LuaScript{
		ID:           "scr_" + name,
		Name:         name,
		Source:       "function on_message(message) end",
		Capabilities: mustCapabilities(capabilities),
		Enabled:      true,
		OwnerID:      "usr_owner",
	}
}

func mustCapabilities(capabilities []string) string {
	raw, err := MarshalCapabilities(capabilities)
	if err != nil {
		panic(err)
	}
	return raw
}

func testRuntime(t *testing.T, scripts *fakeStore, executor Executor) *Runtime {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Enabled = true
	runtime, err := New(cfg, scripts, executor, allowAllHost{}, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return runtime
}

func TestRuntimeLoadsHooksAndCommands(t *testing.T) {
	scripts := newFakeStore(runtimeScript("welcome", CapabilityMessagesRead))
	executor := newFakeExecutor()
	executor.loadHooks["welcome"] = []string{HookMessage, HookCommand}
	executor.loadCmds["welcome"] = []string{"ping"}
	runtime := testRuntime(t, scripts, executor)

	loaded, err := runtime.reload(context.Background(), true)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(loaded) != 1 || !loaded[0].Hooks[HookMessage] {
		t.Fatalf("scripts = %+v", loaded)
	}
	commands := runtime.Commands()
	if commands["ping"].ScriptID != loaded[0].ID {
		t.Fatalf("commands = %+v", commands)
	}
}

func TestRuntimeDispatchMessage(t *testing.T) {
	scripts := newFakeStore(runtimeScript("welcome", CapabilityMessagesRead))
	executor := newFakeExecutor()
	executor.loadHooks["welcome"] = []string{HookMessage}
	executor.hookResult = RunResult{Logs: []LogLine{{Level: "info", Message: "seen"}}}
	runtime := testRuntime(t, scripts, executor)

	runtime.DispatchMessage(context.Background(), MessageEvent{
		ID: "msg_in", ChannelID: "chn_test", Content: "hello",
	})

	runs := executor.recordedRuns()
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want load + hook", len(runs))
	}
	if runs[1].Hook != HookMessage {
		t.Fatalf("hook = %q", runs[1].Hook)
	}
	logs := scripts.storedLogs()
	if len(logs) != 1 || logs[0].Message != "seen" {
		t.Fatalf("logs = %+v", logs)
	}
}

func TestRuntimeDispatchCommand(t *testing.T) {
	scripts := newFakeStore(runtimeScript("welcome", CapabilityMessagesRead))
	executor := newFakeExecutor()
	executor.loadHooks["welcome"] = []string{HookCommand}
	executor.loadCmds["welcome"] = []string{"ping"}
	runtime := testRuntime(t, scripts, executor)

	runtime.DispatchMessage(context.Background(), MessageEvent{
		ID: "msg_in", ChannelID: "chn_test", Content: "!ping hello world",
	})

	var commandRuns []RunRequest
	for _, run := range executor.recordedRuns() {
		if run.Hook == HookCommand {
			commandRuns = append(commandRuns, run)
		}
	}
	if len(commandRuns) != 1 {
		t.Fatalf("command runs = %d", len(commandRuns))
	}
	event, ok := commandRuns[0].Event.(CommandEvent)
	if !ok {
		t.Fatalf("event = %T", commandRuns[0].Event)
	}
	if event.Name != "ping" || event.Args != "hello world" {
		t.Fatalf("event = %+v", event)
	}
}

func TestRuntimeReloadsOnRevisionChange(t *testing.T) {
	scripts := newFakeStore(runtimeScript("first", CapabilityMessagesRead))
	executor := newFakeExecutor()
	executor.loadHooks["first"] = []string{HookMessage}
	executor.loadHooks["second"] = []string{HookMessage}
	runtime := testRuntime(t, scripts, executor)

	runtime.DispatchMessage(context.Background(), MessageEvent{Content: "one"})
	before := len(executor.recordedRuns())

	scripts.setScripts(runtimeScript("second", CapabilityMessagesRead))
	runtime.DispatchMessage(context.Background(), MessageEvent{Content: "two"})

	runs := executor.recordedRuns()
	if len(runs) <= before {
		t.Fatalf("runs = %d, before = %d", len(runs), before)
	}
	last := runs[len(runs)-1]
	if last.Script.Name != "second" {
		t.Fatalf("last script = %q", last.Script.Name)
	}
}

func TestRuntimeSkipsHiddenChannel(t *testing.T) {
	scripts := newFakeStore(runtimeScript("welcome", CapabilityMessagesRead))
	executor := newFakeExecutor()
	executor.loadHooks["welcome"] = []string{HookMessage}
	cfg := DefaultConfig()
	cfg.Enabled = true
	runtime, err := New(cfg, scripts, executor, denyHost{}, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	runtime.DispatchMessage(context.Background(), MessageEvent{
		ChannelID: "chn_hidden", Content: "hello",
	})
	if runs := executor.recordedRuns(); len(runs) != 1 {
		t.Fatalf("runs = %d, want load only", len(runs))
	}
}

func TestRuntimeSkipsMissingCapability(t *testing.T) {
	scripts := newFakeStore(runtimeScript("welcome"))
	executor := newFakeExecutor()
	executor.loadHooks["welcome"] = []string{HookMessage}
	runtime := testRuntime(t, scripts, executor)

	runtime.DispatchMessage(context.Background(), MessageEvent{Content: "hello"})
	if runs := executor.recordedRuns(); len(runs) != 1 {
		t.Fatalf("runs = %d, want load only", len(runs))
	}
}

func TestRuntimeStorageRPC(t *testing.T) {
	scripts := newFakeStore(runtimeScript("welcome", CapabilityMessagesRead, CapabilityStorage))
	executor := newFakeExecutor()
	executor.loadHooks["welcome"] = []string{HookMessage}
	executor.hookFunc = func(req RunRequest) (RunResult, error) {
		if err := req.Handler.SetStorage(context.Background(), req.Script.ID, "counter", "7"); err != nil {
			return RunResult{}, err
		}
		return RunResult{}, nil
	}
	runtime := testRuntime(t, scripts, executor)

	runtime.DispatchMessage(context.Background(), MessageEvent{Content: "hello"})
	scripts.mu.Lock()
	value := scripts.storage[scripts.scripts[0].ID]["counter"]
	scripts.mu.Unlock()
	if value != "7" {
		t.Fatalf("storage = %q", value)
	}
}

func TestRunHandlerEnforcesCapabilitiesAndQuota(t *testing.T) {
	runtime := testRuntime(t, newFakeStore(), newFakeExecutor())
	handler := &runHandler{
		runtime: runtime,
		script:  Script{ID: "scr_test", Capabilities: []string{CapabilityStorage}},
		storage: map[string]string{},
	}

	if _, err := handler.SendMessage(context.Background(), "scr_test", "chn", "hi", nil); !errors.Is(err, ErrCapability) {
		t.Fatalf("send error = %v", err)
	}
	if _, err := handler.GetMember(context.Background(), "scr_test", "usr"); !errors.Is(err, ErrCapability) {
		t.Fatalf("member error = %v", err)
	}
	if err := handler.SetStorage(context.Background(), "scr_test", "k", "v"); err != nil {
		t.Fatalf("storage: %v", err)
	}
	tooBig := make([]byte, MaxStorageValueBytes+1)
	for i := range tooBig {
		tooBig[i] = 'x'
	}
	if err := handler.SetStorage(context.Background(), "scr_test", "big", string(tooBig)); err == nil {
		t.Fatal("oversized storage value accepted")
	}
}

func TestRuntimeCommandConflict(t *testing.T) {
	scripts := newFakeStore(
		runtimeScript("alpha", CapabilityMessagesRead),
		runtimeScript("beta", CapabilityMessagesRead),
	)
	executor := newFakeExecutor()
	executor.loadCmds["alpha"] = []string{"ping"}
	executor.loadCmds["beta"] = []string{"ping"}
	runtime := testRuntime(t, scripts, executor)

	loaded, err := runtime.reload(context.Background(), true)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	commands := runtime.Commands()
	if commands["ping"].ScriptID != loaded[0].ID {
		t.Fatalf("command owner = %+v", commands["ping"])
	}
	logs := scripts.storedLogs()
	if len(logs) != 1 || logs[0].Level != "error" {
		t.Fatalf("logs = %+v", logs)
	}
}

func TestRuntimeQueueDropsWhenFull(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.QueueSize = 1
	scripts := newFakeStore()
	runtime, err := New(cfg, scripts, newFakeExecutor(), allowAllHost{}, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	runtime.NotifyMessage(MessageEvent{Content: "one"})
	runtime.NotifyMessage(MessageEvent{Content: "two"})
	if runtime.Dropped() != 1 {
		t.Fatalf("dropped = %d, want 1", runtime.Dropped())
	}
}

func TestCommandFromContent(t *testing.T) {
	cases := []struct {
		content string
		name    string
		args    string
		ok      bool
	}{
		{"!ping", "ping", "", true},
		{"!ping hello world", "ping", "hello world", true},
		{"!ping   spaced", "ping", "spaced", true},
		{"ping", "", "", false},
		{"!", "", "", false},
		{"!PING", "", "", false},
		{"hello !ping", "", "", false},
	}
	for _, tc := range cases {
		name, args, ok := commandFromContent(tc.content)
		if name != tc.name || args != tc.args || ok != tc.ok {
			t.Errorf("commandFromContent(%q) = %q, %q, %v", tc.content, name, args, ok)
		}
	}
}
