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
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

// ScriptStore is the persistence surface used by the runtime.
type ScriptStore interface {
	EnabledLuaScripts(ctx context.Context) ([]store.LuaScript, error)
	LuaRevision(ctx context.Context) (int64, error)
	LuaStorage(ctx context.Context, scriptID string) (map[string]string, error)
	SetLuaStorage(ctx context.Context, scriptID, key, value string, now time.Time) error
	AppendLuaLog(ctx context.Context, scriptID, level, message string, now time.Time) error
}

// Host performs messages, member lookups, and channel visibility checks for
// scripts. Implementations must enforce the script owner's live permissions;
// they are the security boundary.
type Host interface {
	SendMessage(ctx context.Context, script Script, channelID, content string, replyTo *string) (string, error)
	GetMember(ctx context.Context, userID string) (any, error)
	CanViewChannel(ctx context.Context, script Script, channelID string) (bool, error)
}

// Executor runs one sandbox invocation. Runner implements it; tests substitute
// an in-process fake.
type Executor interface {
	Run(ctx context.Context, cfg Config, req RunRequest) (RunResult, error)
}

type notification struct {
	hook    string
	event   any
	command string
}

// Runtime owns the loaded script set, command registry, event queue, and
// capability enforcement.
type Runtime struct {
	cfg    Config
	store  ScriptStore
	runner Executor
	host   Host
	logger *slog.Logger
	now    func() time.Time

	mu       sync.Mutex
	revision int64
	loaded   bool
	scripts  []Script
	commands map[string]Command

	queue     chan notification
	dropped   uint64
	dropLogAt time.Time

	runs     atomic.Uint64
	failures atomic.Uint64
}

// Stats is a point-in-time scripting snapshot for metrics.
type Stats struct {
	Scripts  int
	Dropped  uint64
	Runs     uint64
	Failures uint64
}

// Stats returns loaded-script, queue, and invocation counters.
func (r *Runtime) Stats() Stats {
	if r == nil {
		return Stats{}
	}
	r.mu.Lock()
	scripts := len(r.scripts)
	dropped := r.dropped
	r.mu.Unlock()
	return Stats{
		Scripts:  scripts,
		Dropped:  dropped,
		Runs:     r.runs.Load(),
		Failures: r.failures.Load(),
	}
}

// New builds a scripting runtime. It does not load scripts until Run.
func New(cfg Config, scripts ScriptStore, runner Executor, host Host, logger *slog.Logger) (*Runtime, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if scripts == nil {
		return nil, fmt.Errorf("lua: script store is required")
	}
	if runner == nil {
		return nil, fmt.Errorf("lua: executor is required")
	}
	if host == nil {
		return nil, fmt.Errorf("lua: host is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Runtime{
		cfg:      cfg,
		store:    scripts,
		runner:   runner,
		host:     host,
		logger:   logger,
		now:      time.Now,
		commands: make(map[string]Command),
		queue:    make(chan notification, cfg.QueueSize),
	}, nil
}

// Enabled reports whether the runtime is active.
func (r *Runtime) Enabled() bool {
	return r != nil && r.cfg.Enabled
}

// Run loads scripts and processes queued events until the context is done.
func (r *Runtime) Run(ctx context.Context) {
	if r == nil || !r.cfg.Enabled {
		return
	}
	if _, err := r.reload(ctx, true); err != nil {
		r.logger.Warn("lua script load failed", "error", err)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-r.queue:
			r.dispatch(ctx, event)
		}
	}
}

// NotifyMessage queues a message event. It never blocks the request path.
func (r *Runtime) NotifyMessage(event MessageEvent) {
	if !r.Enabled() {
		return
	}
	r.enqueue(notification{hook: HookMessage, event: event})
	if name, args, ok := commandFromContent(event.Content); ok {
		command := event
		r.enqueue(notification{
			hook:    HookCommand,
			event:   CommandEvent{Name: name, Args: args, Message: &command},
			command: name,
		})
	}
}

// NotifyMemberJoin queues a member.join event.
func (r *Runtime) NotifyMemberJoin(event MemberEvent) {
	if !r.Enabled() {
		return
	}
	r.enqueue(notification{hook: HookMemberJoin, event: event})
}

// NotifyMemberLeave queues a member.leave event. The nest has no member-remove
// flow yet, so this hook currently has no producer; it is wired for the future.
func (r *Runtime) NotifyMemberLeave(event MemberEvent) {
	if !r.Enabled() {
		return
	}
	r.enqueue(notification{hook: HookMemberLeave, event: event})
}

// NotifyVoice queues a voice.state event.
func (r *Runtime) NotifyVoice(channelID string, state any) {
	if !r.Enabled() {
		return
	}
	raw, err := json.Marshal(state)
	if err != nil {
		r.logger.Warn("lua voice event marshal failed", "channel_id", channelID, "error", err)
		return
	}
	r.enqueue(notification{
		hook:  HookVoiceState,
		event: VoiceEvent{ChannelID: channelID, State: raw},
	})
}

// DispatchMessage runs the message and command hooks synchronously. Tests use
// it to avoid queue timing; production uses NotifyMessage.
func (r *Runtime) DispatchMessage(ctx context.Context, event MessageEvent) {
	if !r.Enabled() {
		return
	}
	r.dispatch(ctx, notification{hook: HookMessage, event: event})
	if name, args, ok := commandFromContent(event.Content); ok {
		command := event
		r.dispatch(ctx, notification{
			hook:    HookCommand,
			event:   CommandEvent{Name: name, Args: args, Message: &command},
			command: name,
		})
	}
}

// Commands returns a snapshot of the live command registry.
func (r *Runtime) Commands() map[string]Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make(map[string]Command, len(r.commands))
	for name, command := range r.commands {
		result[name] = command
	}
	return result
}

// Dropped reports the number of events dropped because the queue was full.
func (r *Runtime) Dropped() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

func (r *Runtime) enqueue(event notification) {
	select {
	case r.queue <- event:
	default:
		r.mu.Lock()
		r.dropped++
		now := time.Now()
		logDrop := now.Sub(r.dropLogAt) >= 10*time.Second
		if logDrop {
			r.dropLogAt = now
		}
		dropped := r.dropped
		r.mu.Unlock()
		if logDrop {
			r.logger.Warn("lua event queue full; dropping events", "dropped_total", dropped)
		}
	}
}

func (r *Runtime) dispatch(ctx context.Context, event notification) {
	scripts, err := r.reload(ctx, false)
	if err != nil {
		r.logger.Warn("lua script reload failed", "error", err)
		return
	}
	if event.hook == HookCommand {
		r.dispatchCommand(ctx, scripts, event)
		return
	}
	capability, ok := HookCapability(event.hook)
	if !ok {
		return
	}
	channelID := eventChannelID(event)
	runs := 0
	for _, script := range scripts {
		if runs >= MaxScriptsPerEvent {
			r.logger.Warn("lua script fan-out limit reached", "hook", event.hook)
			break
		}
		if !script.Hooks[event.hook] || !script.Has(capability) {
			continue
		}
		if channelID != "" && !r.canView(ctx, script, channelID) {
			continue
		}
		runs++
		r.run(ctx, script, event.hook, event.event)
	}
}

func (r *Runtime) dispatchCommand(ctx context.Context, scripts []Script, event notification) {
	command, ok := r.command(event.command)
	if !ok {
		return
	}
	for _, script := range scripts {
		if script.ID != command.ScriptID || !script.Hooks[HookCommand] {
			continue
		}
		if !script.Has(CapabilityMessagesRead) {
			continue
		}
		if channelID := eventChannelID(event); channelID != "" && !r.canView(ctx, script, channelID) {
			return
		}
		r.run(ctx, script, HookCommand, event.event)
		return
	}
}

func (r *Runtime) canView(ctx context.Context, script Script, channelID string) bool {
	allowed, err := r.host.CanViewChannel(ctx, script, channelID)
	if err != nil {
		r.logger.Warn("lua channel visibility check failed",
			"script", script.Name,
			"channel_id", channelID,
			"error", err,
		)
		return false
	}
	return allowed
}

func eventChannelID(event notification) string {
	switch typed := event.event.(type) {
	case MessageEvent:
		return typed.ChannelID
	case CommandEvent:
		if typed.Message != nil {
			return typed.Message.ChannelID
		}
	case VoiceEvent:
		return typed.ChannelID
	}
	return ""
}

func (r *Runtime) run(ctx context.Context, script Script, hook string, event any) {
	r.runs.Add(1)
	storage, err := r.store.LuaStorage(ctx, script.ID)
	if err != nil {
		r.logger.Warn("lua storage read failed", "script", script.Name, "error", err)
		storage = map[string]string{}
	}
	handler := &runHandler{
		runtime:  r,
		script:   script,
		storage:  make(map[string]string, len(storage)),
		commands: make(map[string]string),
	}
	for key, value := range storage {
		handler.storage[key] = value
		handler.storageBytes += len(key) + len(value)
	}
	result, runErr := r.runner.Run(ctx, r.cfg, RunRequest{
		Script:  script,
		Hook:    hook,
		Event:   event,
		Storage: storage,
		Handler: handler,
	})
	for _, line := range result.Logs {
		if err := r.store.AppendLuaLog(ctx, script.ID, line.Level, line.Message, r.now()); err != nil {
			r.logger.Warn("lua log write failed", "script", script.Name, "error", err)
		}
	}
	if runErr != nil {
		r.failures.Add(1)
		r.logger.Warn("lua script failed",
			"script", script.Name,
			"hook", hook,
			"error", runErr,
		)
		if err := r.store.AppendLuaLog(ctx, script.ID, "error", TruncateLog(runErr.Error()), r.now()); err != nil {
			r.logger.Warn("lua error log write failed", "script", script.Name, "error", err)
		}
	}
}

func (r *Runtime) command(name string) (Command, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	command, ok := r.commands[name]
	return command, ok
}

// reload returns the enabled script snapshot. A changed revision rebuilds the
// snapshot and command registry; an unchanged revision reuses them.
func (r *Runtime) reload(ctx context.Context, force bool) ([]Script, error) {
	revision, err := r.store.LuaRevision(ctx)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.loaded && r.revision == revision && !force {
		scripts := append([]Script(nil), r.scripts...)
		r.mu.Unlock()
		return scripts, nil
	}
	r.mu.Unlock()

	rows, err := r.store.EnabledLuaScripts(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) > r.cfg.MaxScripts {
		return nil, fmt.Errorf("%w: %d enabled scripts exceeds the limit of %d", ErrLimit, len(rows), r.cfg.MaxScripts)
	}

	scripts := make([]Script, 0, len(rows))
	commands := make(map[string]Command)
	for _, row := range rows {
		capabilities, err := ParseCapabilities(row.Capabilities)
		if err != nil {
			r.logger.Warn("lua capability manifest invalid",
				"script", row.Name,
				"error", err,
			)
			continue
		}
		script := Script{
			ID:           row.ID,
			Name:         row.Name,
			Source:       row.Source,
			OwnerID:      row.OwnerID,
			Capabilities: capabilities,
			Enabled:      row.Enabled,
			CreatedAt:    row.CreatedAt,
			UpdatedAt:    row.UpdatedAt,
			Hooks:        map[string]bool{},
		}
		if err := ValidateSource(script.Source); err != nil {
			r.logger.Warn("lua source invalid", "script", script.Name, "error", err)
			script.LoadError = err.Error()
			scripts = append(scripts, script)
			continue
		}
		storage, err := r.store.LuaStorage(ctx, script.ID)
		if err != nil {
			r.logger.Warn("lua storage read failed", "script", script.Name, "error", err)
			storage = map[string]string{}
		}
		handler := &runHandler{
			runtime:     r,
			script:      script,
			storage:     make(map[string]string, len(storage)),
			commands:    make(map[string]string),
			commandSink: commands,
			dryRun:      true,
		}
		for key, value := range storage {
			handler.storage[key] = value
			handler.storageBytes += len(key) + len(value)
		}
		result, loadErr := r.runner.Run(ctx, r.cfg, RunRequest{
			Script:  script,
			Hook:    "",
			Storage: storage,
			DryRun:  true,
			Handler: handler,
		})
		for _, hook := range result.Hooks {
			if ValidHook(hook) {
				script.Hooks[hook] = true
			}
		}
		for _, line := range result.Logs {
			if err := r.store.AppendLuaLog(ctx, script.ID, line.Level, line.Message, r.now()); err != nil {
				r.logger.Warn("lua log write failed", "script", script.Name, "error", err)
			}
		}
		if loadErr != nil {
			script.LoadError = loadErr.Error()
			r.logger.Warn("lua script load failed", "script", script.Name, "error", loadErr)
			if err := r.store.AppendLuaLog(ctx, script.ID, "error", TruncateLog(loadErr.Error()), r.now()); err != nil {
				r.logger.Warn("lua error log write failed", "script", script.Name, "error", err)
			}
		}
		for name, command := range handler.commands {
			commands[name] = Command{Name: name, Description: command, ScriptID: script.ID}
		}
		scripts = append(scripts, script)
	}

	r.mu.Lock()
	r.scripts = scripts
	r.commands = commands
	r.revision = revision
	r.loaded = true
	r.mu.Unlock()
	return append([]Script(nil), scripts...), nil
}

type runHandler struct {
	runtime      *Runtime
	script       Script
	storage      map[string]string
	storageBytes int
	commands     map[string]string
	commandSink  map[string]Command
	dryRun       bool
}

func (h *runHandler) SendMessage(ctx context.Context, scriptID, channelID, content string, replyTo *string) (string, error) {
	if scriptID != h.script.ID {
		return "", fmt.Errorf("%w: script mismatch", ErrCapability)
	}
	if !h.script.Has(CapabilityMessagesSend) {
		return "", fmt.Errorf("%w: %s is required", ErrCapability, CapabilityMessagesSend)
	}
	if h.dryRun {
		return "", fmt.Errorf("messages are unavailable during validation")
	}
	if h.runtime.host == nil {
		return "", fmt.Errorf("messaging is unavailable")
	}
	if len(content) == 0 || len(content) > MaxContentBytes {
		return "", fmt.Errorf("content must be between 1 and %d bytes", MaxContentBytes)
	}
	if replyTo != nil && !strings.HasPrefix(*replyTo, "msg_") {
		return "", fmt.Errorf("reply_to must be a message ID")
	}
	return h.runtime.host.SendMessage(ctx, h.script, channelID, content, replyTo)
}

func (h *runHandler) GetMember(ctx context.Context, scriptID, userID string) (any, error) {
	if scriptID != h.script.ID {
		return nil, fmt.Errorf("%w: script mismatch", ErrCapability)
	}
	if !h.script.Has(CapabilityMembersRead) {
		return nil, fmt.Errorf("%w: %s is required", ErrCapability, CapabilityMembersRead)
	}
	if h.runtime.host == nil {
		return nil, fmt.Errorf("member lookup is unavailable")
	}
	return h.runtime.host.GetMember(ctx, userID)
}

func (h *runHandler) SetStorage(ctx context.Context, scriptID, key, value string) error {
	if scriptID != h.script.ID {
		return fmt.Errorf("%w: script mismatch", ErrCapability)
	}
	if !h.script.Has(CapabilityStorage) {
		return fmt.Errorf("%w: %s is required", ErrCapability, CapabilityStorage)
	}
	if h.dryRun {
		return fmt.Errorf("storage is unavailable during validation")
	}
	if err := ValidateStorageKey(key); err != nil {
		return err
	}
	if len(value) > MaxStorageValueBytes {
		return fmt.Errorf("value must be at most %d bytes", MaxStorageValueBytes)
	}
	previous, existed := h.storage[key]
	total := h.storageBytes
	if existed {
		total -= len(previous)
	} else {
		total += len(key)
	}
	total += len(value)
	if total > h.runtime.cfg.StorageBytes {
		return fmt.Errorf("%w: storage quota of %d bytes exceeded", ErrLimit, h.runtime.cfg.StorageBytes)
	}
	if err := h.runtime.store.SetLuaStorage(ctx, h.script.ID, key, value, h.runtime.now()); err != nil {
		return err
	}
	h.storage[key] = value
	h.storageBytes = total
	return nil
}

func (h *runHandler) RegisterCommand(ctx context.Context, scriptID, name, description string) error {
	if scriptID != h.script.ID {
		return fmt.Errorf("%w: script mismatch", ErrCapability)
	}
	if !h.script.Has(CapabilityMessagesRead) {
		return fmt.Errorf("%w: %s is required to register commands", ErrCapability, CapabilityMessagesRead)
	}
	if err := ValidateName(name); err != nil {
		return err
	}
	if len(description) > 200 {
		return fmt.Errorf("description must be at most 200 bytes")
	}
	if h.commandSink != nil {
		// Load mode: build the replacement registry without touching the live one.
		if existing, ok := h.commandSink[name]; ok && existing.ScriptID != h.script.ID {
			return fmt.Errorf("%w: command %q is already registered", ErrConflict, name)
		}
		h.commandSink[name] = Command{Name: name, Description: description, ScriptID: h.script.ID}
		h.commands[name] = description
		return nil
	}
	if existing, ok := h.runtime.command(name); ok && existing.ScriptID != h.script.ID {
		return fmt.Errorf("%w: command %q is already registered", ErrConflict, name)
	}
	if err := h.runtime.registerCommand(Command{
		Name:        name,
		Description: description,
		ScriptID:    h.script.ID,
	}); err != nil {
		return err
	}
	h.commands[name] = description
	return nil
}

func (r *Runtime) registerCommand(command Command) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.commands[command.Name]; ok && existing.ScriptID != command.ScriptID {
		return fmt.Errorf("%w: command %q is already registered", ErrConflict, command.Name)
	}
	r.commands[command.Name] = command
	return nil
}

// CommandEvent is the on_command hook argument.
type CommandEvent struct {
	Name    string        `json:"name"`
	Args    string        `json:"args"`
	Message *MessageEvent `json:"message"`
}

func commandFromContent(content string) (string, string, bool) {
	if !strings.HasPrefix(content, CommandPrefix) {
		return "", "", false
	}
	rest := strings.TrimSpace(content[len(CommandPrefix):])
	if rest == "" {
		return "", "", false
	}
	name, args, _ := strings.Cut(rest, " ")
	if !namePattern.MatchString(name) {
		return "", "", false
	}
	return name, strings.TrimSpace(args), true
}
