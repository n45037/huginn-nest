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
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// ScriptError is a Lua-level failure: syntax error, runtime error, timeout, or
// an exceeded limit. The nest keeps running.
type ScriptError struct {
	Message string
}

func (e *ScriptError) Error() string {
	return "lua: " + e.Message
}

// Runner launches short-lived sandbox processes and speaks the JSON-lines
// protocol with them.
type Runner struct {
	path   string
	args   []string
	env    []string
	logger *slog.Logger
}

// NewRunner builds a runner for the given executable. A non-empty args list is
// appended to every child command.
func NewRunner(path string, args ...string) *Runner {
	return &Runner{
		path:   path,
		args:   append([]string(nil), args...),
		env:    []string{},
		logger: slog.Default(),
	}
}

// SetEnv replaces the child environment. The default is empty, so nest secrets
// are never inherited by a sandbox process.
func (r *Runner) SetEnv(env []string) {
	r.env = append([]string(nil), env...)
}

// SetLogger sets the runner logger.
func (r *Runner) SetLogger(logger *slog.Logger) {
	if logger != nil {
		r.logger = logger
	}
}

// Run executes one sandbox invocation. Infrastructure failures (spawn, protocol,
// timeout, crash) return an error; Lua errors return a ScriptError after the
// child exits cleanly.
func (r *Runner) Run(ctx context.Context, cfg Config, req RunRequest) (RunResult, error) {
	if r.path == "" {
		return RunResult{}, errors.New("lua: runner has no executable")
	}
	event, err := marshalEvent(req.Event)
	if err != nil {
		return RunResult{}, err
	}
	job := wireJob{
		ScriptID:     req.Script.ID,
		ScriptName:   req.Script.Name,
		Source:       req.Script.Source,
		Hook:         req.Hook,
		Event:        event,
		Storage:      req.Storage,
		Capabilities: req.Script.Capabilities,
		TimeoutMS:    int(cfg.Timeout / time.Millisecond),
		MemoryMB:     cfg.MemoryMB,
		StorageBytes: cfg.StorageBytes,
		DryRun:       req.DryRun,
	}
	jobJSON, err := json.Marshal(job)
	if err != nil {
		return RunResult{}, fmt.Errorf("lua: marshal job: %w", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, cfg.Timeout+3*time.Second)
	defer cancel()

	//nolint:gosec // The executable is the nest binary and args are fixed at construction.
	cmd := exec.CommandContext(runCtx, r.path, r.args...)
	cmd.Env = append([]string{}, r.env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return RunResult{}, fmt.Errorf("lua: open stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return RunResult{}, fmt.Errorf("lua: open stdout: %w", err)
	}
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return RunResult{}, fmt.Errorf("lua: start sandbox: %w", err)
	}

	if _, err := stdin.Write(append(jobJSON, '\n')); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return RunResult{}, fmt.Errorf("lua: write job: %w", err)
	}

	result := RunResult{}
	handler := req.Handler
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	var scriptErr string
	var protocolErr error
	calls := 0

	for scanner.Scan() {
		var message wireMessage
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			protocolErr = fmt.Errorf("lua: invalid sandbox message: %w", err)
			break
		}
		switch message.Type {
		case "call":
			calls++
			if calls > MaxCallsPerRun {
				if err := writeResponse(stdin, wireResponse{
					Type:  "response",
					ID:    message.ID,
					Error: "call limit exceeded",
				}); err != nil {
					protocolErr = fmt.Errorf("lua: write response: %w", err)
					break
				}
				continue
			}
			response := r.handleCall(runCtx, handler, req.Script.ID, message)
			if err := writeResponse(stdin, response); err != nil {
				protocolErr = fmt.Errorf("lua: write response: %w", err)
			}
		case "log":
			if len(result.Logs) < MaxLogsPerRun {
				level := message.Level
				if ValidateLogLevel(level) != nil {
					level = "info"
				}
				result.Logs = append(result.Logs, LogLine{
					Level:   level,
					Message: TruncateLog(message.Message),
				})
			}
		case "error":
			scriptErr = message.Message
		case "done":
			result.Hooks = append([]string(nil), message.Hooks...)
		default:
			protocolErr = fmt.Errorf("lua: unknown sandbox message type %q", message.Type)
		}
		if protocolErr != nil {
			break
		}
		if message.Type == "done" {
			break
		}
	}
	if err := scanner.Err(); err != nil && protocolErr == nil {
		protocolErr = fmt.Errorf("lua: read sandbox output: %w", err)
	}
	result.Calls = calls

	_ = stdin.Close()
	waitErr := waitForProcess(cmd, 2*time.Second)
	if protocolErr != nil {
		_ = cmd.Process.Kill()
		return result, protocolErr
	}
	if runCtx.Err() != nil && ctx.Err() == nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return result, &ScriptError{Message: "execution timed out"}
		}
		return result, fmt.Errorf("lua: sandbox cancelled: %w", runCtx.Err())
	}
	if scriptErr != "" {
		return result, &ScriptError{Message: scriptErr}
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 3 {
			return result, fmt.Errorf("%w: memory limit exceeded", ErrLimit)
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = waitErr.Error()
		}
		return result, fmt.Errorf("lua: sandbox exited: %s", detail)
	}
	r.logger.Debug("lua sandbox finished",
		"script", req.Script.Name,
		"hook", req.Hook,
		"calls", calls,
	)
	return result, nil
}

func (r *Runner) handleCall(ctx context.Context, handler CallHandler, scriptID string, message wireMessage) wireResponse {
	response := wireResponse{Type: "response", ID: message.ID}
	if handler == nil {
		response.Error = "host calls are unavailable"
		return response
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	switch message.Method {
	case "send_message":
		var args struct {
			ChannelID string  `json:"channel_id"`
			Content   string  `json:"content"`
			ReplyTo   *string `json:"reply_to"`
		}
		if err := json.Unmarshal(message.Args, &args); err != nil {
			response.Error = "invalid arguments"
			return response
		}
		id, err := handler.SendMessage(callCtx, scriptID, args.ChannelID, args.Content, args.ReplyTo)
		if err != nil {
			response.Error = err.Error()
			return response
		}
		response.OK = true
		response.Value, _ = json.Marshal(id)
	case "get_member":
		var args struct {
			UserID string `json:"user_id"`
		}
		if err := json.Unmarshal(message.Args, &args); err != nil {
			response.Error = "invalid arguments"
			return response
		}
		member, err := handler.GetMember(callCtx, scriptID, args.UserID)
		if err != nil {
			response.Error = err.Error()
			return response
		}
		value, err := json.Marshal(member)
		if err != nil {
			response.Error = "member payload unavailable"
			return response
		}
		response.OK = true
		response.Value = value
	case "set_storage":
		var args struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal(message.Args, &args); err != nil {
			response.Error = "invalid arguments"
			return response
		}
		if err := handler.SetStorage(callCtx, scriptID, args.Key, args.Value); err != nil {
			response.Error = err.Error()
			return response
		}
		response.OK = true
		response.Value = json.RawMessage(`true`)
	case "register_command":
		var args struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal(message.Args, &args); err != nil {
			response.Error = "invalid arguments"
			return response
		}
		if err := handler.RegisterCommand(callCtx, scriptID, args.Name, args.Description); err != nil {
			response.Error = err.Error()
			return response
		}
		response.OK = true
		response.Value = json.RawMessage(`true`)
	default:
		response.Error = "unknown method"
	}
	return response
}

func writeResponse(w io.Writer, response wireResponse) error {
	raw, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = w.Write(append(raw, '\n'))
	return err
}

func marshalEvent(event any) (json.RawMessage, error) {
	if event == nil {
		return nil, nil
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("lua: marshal event: %w", err)
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("%w: event payload is too large", ErrLimit)
	}
	return raw, nil
}

func waitForProcess(cmd *exec.Cmd, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return <-done
	}
}

type limitedBuffer struct {
	mu        sync.Mutex
	buffer    strings.Builder
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(data) > remaining {
			b.buffer.Write(data[:remaining])
			b.truncated = true
		} else {
			b.buffer.Write(data)
		}
	} else {
		b.truncated = true
	}
	return len(data), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	value := b.buffer.String()
	if b.truncated {
		value += "…"
	}
	return value
}
