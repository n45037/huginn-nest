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
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	glua "github.com/yuin/gopher-lua"
)

// WorkerEnv is the environment variable that switches an executable into
// sandbox-worker mode. The nest binary honors it before loading config; the test
// binary honors it in TestMain.
const WorkerEnv = "HUGINN_LUA_WORKER"

// RunWorker serves one sandbox job from in and writes JSON lines to out. It is
// the child-process entrypoint; it never touches the database or network.
func RunWorker(in io.Reader, out io.Writer) int {
	reader := bufio.NewReaderSize(in, 1<<20)
	decoder := json.NewDecoder(reader)
	emitter := &emitter{enc: json.NewEncoder(out)}

	var job wireJob
	if err := decoder.Decode(&job); err != nil {
		_ = emitter.send(wireMessage{Type: "error", Message: "invalid sandbox job: " + err.Error()})
		return 1
	}
	if err := validateJob(job); err != nil {
		_ = emitter.send(wireMessage{Type: "error", Message: err.Error()})
		return 1
	}

	timeout := time.Duration(job.TimeoutMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	worker := &worker{
		job:          job,
		em:           emitter,
		in:           decoder,
		storage:      make(map[string]string, len(job.Storage)),
		commands:     make(map[string]string),
		capabilities: make(map[string]bool, len(job.Capabilities)),
		dryRun:       job.DryRun,
	}
	for key, value := range job.Storage {
		worker.storage[key] = value
		worker.storageBytes += len(key) + len(value)
	}
	for _, capability := range job.Capabilities {
		worker.capabilities[capability] = true
	}

	state, err := newSandboxState(worker, ctx)
	if err != nil {
		_ = emitter.send(wireMessage{Type: "error", Message: err.Error()})
		return 1
	}
	defer state.Close()

	stopWatch := watchMemory(job.MemoryMB)
	defer stopWatch()

	if err := state.DoString(job.Source); err != nil {
		message := worker.errorText(err)
		if ctx.Err() == context.DeadlineExceeded {
			message = "execution timed out"
		}
		_ = emitter.send(wireMessage{Type: "error", Message: message})
		_ = emitter.send(wireMessage{Type: "done"})
		return 0
	}

	hooks := implementedHooks(state)
	if job.Hook == "" {
		_ = emitter.send(wireMessage{Type: "done", Hooks: hooks})
		return 0
	}

	hookValue, ok := state.GetGlobal(job.Hook).(*glua.LFunction)
	if !ok || hookValue == nil {
		_ = emitter.send(wireMessage{Type: "done", Hooks: hooks})
		return 0
	}

	var event any
	if len(job.Event) > 0 {
		if err := json.Unmarshal(job.Event, &event); err != nil {
			_ = emitter.send(wireMessage{Type: "error", Message: "invalid event payload"})
			_ = emitter.send(wireMessage{Type: "done", Hooks: hooks})
			return 0
		}
	}
	eventValue := toLValue(state, event)
	err = state.CallByParam(glua.P{Fn: hookValue, NRet: 0, Protect: true}, eventValue)
	if err != nil {
		message := worker.errorText(err)
		if ctx.Err() == context.DeadlineExceeded {
			message = "execution timed out"
		}
		_ = emitter.send(wireMessage{Type: "error", Message: message})
	}
	_ = emitter.send(wireMessage{Type: "done", Hooks: hooks})
	return 0
}

type worker struct {
	job          wireJob
	em           *emitter
	in           *json.Decoder
	storage      map[string]string
	storageBytes int
	commands     map[string]string
	capabilities map[string]bool
	dryRun       bool
	nextID       int64
	calls        int
	logs         int
}

func (w *worker) has(capability string) bool {
	return w.capabilities[capability]
}

func (w *worker) requireCapability(capability string) error {
	if !w.has(capability) {
		return fmt.Errorf("capability %s is required", capability)
	}
	return nil
}

func (w *worker) errorText(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if len(message) > 2048 {
		message = message[:2048]
	}
	return message
}

func (w *worker) log(level, message string) {
	if w.logs >= MaxLogsPerRun {
		return
	}
	if ValidateLogLevel(level) != nil {
		level = "info"
	}
	w.logs++
	_ = w.em.send(wireMessage{Type: "log", Level: level, Message: TruncateLog(message)})
}

func (w *worker) call(method string, args any) (json.RawMessage, error) {
	if w.calls >= MaxCallsPerRun {
		return nil, errors.New("call limit exceeded")
	}
	w.calls++
	w.nextID++
	rawArgs, err := json.Marshal(args)
	if err != nil {
		return nil, errors.New("invalid arguments")
	}
	if err := w.em.send(wireMessage{
		Type:   "call",
		ID:     w.nextID,
		Method: method,
		Args:   rawArgs,
	}); err != nil {
		return nil, errors.New("sandbox output unavailable")
	}
	var response wireResponse
	if err := w.in.Decode(&response); err != nil {
		return nil, errors.New("sandbox input unavailable")
	}
	if response.Type != "response" || response.ID != w.nextID {
		return nil, errors.New("sandbox protocol error")
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "host call failed"
		}
		return nil, errors.New(response.Error)
	}
	return response.Value, nil
}

func newSandboxState(w *worker, ctx context.Context) (*glua.LState, error) {
	state := glua.NewState(glua.Options{
		SkipOpenLibs:    true,
		CallStackSize:   128,
		RegistrySize:    1024,
		RegistryMaxSize: 8192,
	})
	for _, lib := range []struct {
		name string
		open glua.LGFunction
	}{
		{name: glua.BaseLibName, open: glua.OpenBase},
		{name: glua.TabLibName, open: glua.OpenTable},
		{name: glua.StringLibName, open: glua.OpenString},
		{name: glua.MathLibName, open: glua.OpenMath},
	} {
		state.Push(state.NewFunction(lib.open))
		state.Push(glua.LString(lib.name))
		if err := state.PCall(1, 0, nil); err != nil {
			state.Close()
			return nil, fmt.Errorf("open lua library %s: %w", lib.name, err)
		}
	}
	// The allowlist is base, table, string, and math. The base library still
	// contains loaders and environment access; remove them explicitly.
	for _, name := range []string{
		"dofile", "loadfile", "load", "loadstring", "getfenv", "setfenv",
		"collectgarbage", "module", "require", "newproxy", "_printregs",
	} {
		state.SetGlobal(name, glua.LNil)
	}
	state.SetGlobal("print", state.NewFunction(func(l *glua.LState) int {
		count := l.GetTop()
		parts := make([]string, 0, count)
		for i := 1; i <= count; i++ {
			parts = append(parts, l.ToStringMeta(l.Get(i)).String())
		}
		w.log("info", strings.Join(parts, "\t"))
		return 0
	}))

	module := state.NewTable()
	state.SetFuncs(module, map[string]glua.LGFunction{
		"send_message":     w.sendMessage,
		"reply":            w.reply,
		"get_member":       w.getMember,
		"register_command": w.registerCommand,
		"storage_get":      w.storageGet,
		"storage_set":      w.storageSet,
		"log":              w.logCall,
	})
	state.SetGlobal("huginn", module)
	state.SetContext(ctx)
	return state, nil
}

func (w *worker) sendMessage(l *glua.LState) int {
	if err := w.requireCapability(CapabilityMessagesSend); err != nil {
		return pushError(l, err)
	}
	channelID := l.CheckString(1)
	content := l.CheckString(2)
	if len(content) > MaxContentBytes {
		return pushError(l, fmt.Errorf("content must be at most %d bytes", MaxContentBytes))
	}
	if w.dryRun {
		return pushError(l, errors.New("messages are unavailable during validation"))
	}
	value, err := w.call("send_message", map[string]any{
		"channel_id": channelID,
		"content":    content,
	})
	if err != nil {
		return pushError(l, err)
	}
	var messageID string
	if err := json.Unmarshal(value, &messageID); err != nil {
		return pushError(l, errors.New("invalid host response"))
	}
	l.Push(glua.LString(messageID))
	return 1
}

func (w *worker) reply(l *glua.LState) int {
	if err := w.requireCapability(CapabilityMessagesSend); err != nil {
		return pushError(l, err)
	}
	message := l.CheckTable(1)
	content := l.CheckString(2)
	messageID := message.RawGetString("id")
	channelID := message.RawGetString("channel_id")
	if messageID.Type() != glua.LTString || channelID.Type() != glua.LTString {
		return pushError(l, errors.New("reply expects a message with id and channel_id"))
	}
	if len(content) > MaxContentBytes {
		return pushError(l, fmt.Errorf("content must be at most %d bytes", MaxContentBytes))
	}
	if w.dryRun {
		return pushError(l, errors.New("messages are unavailable during validation"))
	}
	replyTo := messageID.String()
	value, err := w.call("send_message", map[string]any{
		"channel_id": channelID.String(),
		"content":    content,
		"reply_to":   replyTo,
	})
	if err != nil {
		return pushError(l, err)
	}
	var id string
	if err := json.Unmarshal(value, &id); err != nil {
		return pushError(l, errors.New("invalid host response"))
	}
	l.Push(glua.LString(id))
	return 1
}

func (w *worker) getMember(l *glua.LState) int {
	if err := w.requireCapability(CapabilityMembersRead); err != nil {
		return pushError(l, err)
	}
	userID := l.CheckString(1)
	value, err := w.call("get_member", map[string]any{"user_id": userID})
	if err != nil {
		return pushError(l, err)
	}
	if len(value) == 0 || string(value) == "null" {
		l.Push(glua.LNil)
		return 1
	}
	var member any
	if err := json.Unmarshal(value, &member); err != nil {
		return pushError(l, errors.New("invalid host response"))
	}
	l.Push(toLValue(l, member))
	return 1
}

func (w *worker) registerCommand(l *glua.LState) int {
	name := l.CheckString(1)
	description := l.OptString(2, "")
	if err := ValidateName(name); err != nil {
		return pushError(l, err)
	}
	if len(description) > 200 {
		return pushError(l, errors.New("description must be at most 200 bytes"))
	}
	if existing, ok := w.commands[name]; ok && existing == description {
		l.Push(glua.LTrue)
		return 1
	}
	if _, err := w.call("register_command", map[string]any{
		"name":        name,
		"description": description,
	}); err != nil {
		return pushError(l, err)
	}
	w.commands[name] = description
	l.Push(glua.LTrue)
	return 1
}

func (w *worker) storageGet(l *glua.LState) int {
	if err := w.requireCapability(CapabilityStorage); err != nil {
		return pushError(l, err)
	}
	key := l.CheckString(1)
	if err := ValidateStorageKey(key); err != nil {
		return pushError(l, err)
	}
	value, ok := w.storage[key]
	if !ok {
		l.Push(glua.LNil)
		return 1
	}
	l.Push(glua.LString(value))
	return 1
}

func (w *worker) storageSet(l *glua.LState) int {
	if err := w.requireCapability(CapabilityStorage); err != nil {
		return pushError(l, err)
	}
	key := l.CheckString(1)
	value := l.CheckString(2)
	if err := ValidateStorageKey(key); err != nil {
		return pushError(l, err)
	}
	if len(value) > MaxStorageValueBytes {
		return pushError(l, fmt.Errorf("value must be at most %d bytes", MaxStorageValueBytes))
	}
	previous, existed := w.storage[key]
	total := w.storageBytes
	if existed {
		total -= len(previous)
	} else {
		total += len(key)
	}
	total += len(value)
	if total > w.job.StorageBytes {
		return pushError(l, fmt.Errorf("storage quota of %d bytes exceeded", w.job.StorageBytes))
	}
	if w.dryRun {
		// Validation compiles and discovers commands but never persists.
		w.storage[key] = value
		w.storageBytes = total
		l.Push(glua.LTrue)
		return 1
	}
	if _, err := w.call("set_storage", map[string]any{
		"key":   key,
		"value": value,
	}); err != nil {
		return pushError(l, err)
	}
	w.storage[key] = value
	w.storageBytes = total
	l.Push(glua.LTrue)
	return 1
}

func (w *worker) logCall(l *glua.LState) int {
	level := l.CheckString(1)
	message := l.CheckString(2)
	if err := ValidateLogLevel(level); err != nil {
		return pushError(l, err)
	}
	w.log(level, message)
	l.Push(glua.LTrue)
	return 1
}

func pushError(l *glua.LState, err error) int {
	l.Push(glua.LNil)
	l.Push(glua.LString(err.Error()))
	return 2
}

func implementedHooks(state *glua.LState) []string {
	hooks := make([]string, 0, 5)
	for _, hook := range []string{
		HookMessage, HookMemberJoin, HookMemberLeave, HookVoiceState, HookCommand,
	} {
		if fn, ok := state.GetGlobal(hook).(*glua.LFunction); ok && fn != nil {
			hooks = append(hooks, hook)
		}
	}
	return hooks
}

func toLValue(state *glua.LState, value any) glua.LValue {
	switch typed := value.(type) {
	case nil:
		return glua.LNil
	case bool:
		return glua.LBool(typed)
	case string:
		return glua.LString(typed)
	case float64:
		return glua.LNumber(typed)
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return glua.LNil
		}
		return glua.LNumber(number)
	case map[string]any:
		table := state.NewTable()
		for key, entry := range typed {
			table.RawSetString(key, toLValue(state, entry))
		}
		return table
	case []any:
		table := state.NewTable()
		for index, entry := range typed {
			table.RawSetInt(index+1, toLValue(state, entry))
		}
		return table
	default:
		return glua.LNil
	}
}

func watchMemory(limitMB int) func() {
	if limitMB <= 0 {
		return func() {}
	}
	limit := uint64(limitMB) << 20
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				var stats runtime.MemStats
				runtime.ReadMemStats(&stats)
				if stats.Alloc > limit {
					// The sandbox process is disposable. Exiting here protects the
					// nest even if the Lua VM is mid-allocation. Exit code 3 is the
					// parent's memory-limit signal.
					os.Exit(3)
				}
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
	}
}

func validateJob(job wireJob) error {
	if err := ValidateSource(job.Source); err != nil {
		return err
	}
	if job.Hook != "" && !ValidHook(job.Hook) {
		return fmt.Errorf("unknown hook %q", job.Hook)
	}
	if job.TimeoutMS < 10 || job.TimeoutMS > 10000 {
		return errors.New("invalid timeout")
	}
	if job.MemoryMB < 1 || job.MemoryMB > 1024 {
		return errors.New("invalid memory limit")
	}
	if job.StorageBytes < 0 || job.StorageBytes > MaxStorageBytes {
		return errors.New("invalid storage quota")
	}
	for _, capability := range job.Capabilities {
		if !knownCapability(capability) {
			return fmt.Errorf("unknown capability %q", capability)
		}
	}
	return nil
}

type emitter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (e *emitter) send(message wireMessage) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.enc.Encode(message)
}
