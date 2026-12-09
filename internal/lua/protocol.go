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
)

// wireJob is the first JSON line sent to a sandbox process. A hook value of ""
// means "load only": compile the source, run its top level, and report the
// hooks it defines.
type wireJob struct {
	ScriptID     string            `json:"script_id"`
	ScriptName   string            `json:"script_name"`
	Source       string            `json:"source"`
	Hook         string            `json:"hook"`
	Event        json.RawMessage   `json:"event,omitempty"`
	Storage      map[string]string `json:"storage,omitempty"`
	Capabilities []string          `json:"capabilities"`
	TimeoutMS    int               `json:"timeout_ms"`
	MemoryMB     int               `json:"memory_mb"`
	StorageBytes int               `json:"storage_bytes"`
	DryRun       bool              `json:"dry_run"`
}

// wireMessage is one JSON line emitted by the sandbox process.
type wireMessage struct {
	Type    string          `json:"type"`
	ID      int64           `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	Level   string          `json:"level,omitempty"`
	Message string          `json:"message,omitempty"`
	Hooks   []string        `json:"hooks,omitempty"`
}

// wireResponse is one JSON line sent back to the sandbox process.
type wireResponse struct {
	Type  string          `json:"type"`
	ID    int64           `json:"id"`
	OK    bool            `json:"ok"`
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
}

// CallHandler performs capability-checked side effects on behalf of a sandbox.
// Implementations must re-check the script manifest; the child's checks are not
// a security boundary.
type CallHandler interface {
	SendMessage(ctx context.Context, scriptID, channelID, content string, replyTo *string) (string, error)
	GetMember(ctx context.Context, scriptID, userID string) (any, error)
	SetStorage(ctx context.Context, scriptID, key, value string) error
	RegisterCommand(ctx context.Context, scriptID, name, description string) error
}

// RunRequest is one sandbox invocation.
type RunRequest struct {
	Script  Script
	Hook    string
	Event   any
	Storage map[string]string
	DryRun  bool
	Handler CallHandler
}

// LogLine is one log line emitted by a script.
type LogLine struct {
	Level   string
	Message string
}

// RunResult is the outcome of a sandbox invocation.
type RunResult struct {
	Hooks []string
	Logs  []LogLine
	Calls int
}
