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

// Package lua implements the sandboxed, capability-scoped Lua scripting runtime.
package lua

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Script capabilities. A script receives only what its manifest lists, and the
// parent process re-checks every capability before performing a side effect.
const (
	CapabilityMessagesSend = "messages.send"
	CapabilityMessagesRead = "messages.read"
	CapabilityMembersRead  = "members.read"
	CapabilityVoiceRead    = "voice.read"
	CapabilityStorage      = "storage"
)

// Event hooks a script may implement at the top level.
const (
	HookMessage     = "on_message"
	HookMemberJoin  = "on_member_join"
	HookMemberLeave = "on_member_leave"
	HookVoiceState  = "on_voice_state"
	HookCommand     = "on_command"
)

// CommandPrefix is the text prefix for script commands. Commands are dispatched
// from ordinary message content; the pinned v1 spec has no command-discovery
// event.
const CommandPrefix = "!"

const (
	// MaxSourceBytes bounds an installed script file.
	MaxSourceBytes = 256 << 10
	// MaxNameLength bounds script and command names.
	MaxNameLength = 32
	// MaxStorageBytes bounds one script's persistent key/value storage.
	MaxStorageBytes = 64 << 10
	// MaxStorageValueBytes bounds one storage value.
	MaxStorageValueBytes = 8 << 10
	// MaxStorageKeyBytes bounds one storage key.
	MaxStorageKeyBytes = 64
	// MaxLogMessageBytes bounds one stored log line.
	MaxLogMessageBytes = 1000
	// MaxLogsPerRun bounds log lines emitted by one hook invocation.
	MaxLogsPerRun = 100
	// MaxCallsPerRun bounds side-effecting host calls per invocation.
	MaxCallsPerRun = 50
	// MaxScriptsPerEvent bounds how many scripts one event may run.
	MaxScriptsPerEvent = 8
	// MaxQueueSize bounds the asynchronous event queue.
	MaxQueueSize = 1024
	// MaxScripts bounds the installed script count.
	MaxScripts = 64
	// MaxContentBytes matches the message length limit used by the API.
	MaxContentBytes = 4000
)

var (
	// ErrDisabled is returned when the runtime is disabled.
	ErrDisabled = errors.New("lua: runtime is disabled")
	// ErrLimit is returned when a script exceeds a resource or quota limit.
	ErrLimit = errors.New("lua: limit exceeded")
	// ErrNotFound is returned for unknown scripts or commands.
	ErrNotFound = errors.New("lua: not found")
	// ErrConflict is returned for duplicate names or commands.
	ErrConflict = errors.New("lua: conflict")
	// ErrCapability is returned when a capability is missing.
	ErrCapability = errors.New("lua: capability denied")
)

var (
	namePattern       = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	storageKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
)

// Config configures the scripting runtime.
type Config struct {
	Enabled      bool
	Timeout      time.Duration
	MemoryMB     int
	QueueSize    int
	MaxScripts   int
	StorageBytes int
}

// DefaultConfig returns the baseline runtime configuration.
func DefaultConfig() Config {
	return Config{
		Enabled:      false,
		Timeout:      500 * time.Millisecond,
		MemoryMB:     32,
		QueueSize:    256,
		MaxScripts:   MaxScripts,
		StorageBytes: MaxStorageBytes,
	}
}

// Validate rejects unsafe runtime settings.
func (c Config) Validate() error {
	var errs []error
	if c.Timeout < 50*time.Millisecond || c.Timeout > 5*time.Second {
		errs = append(errs, errors.New("lua: timeout must be between 50ms and 5s"))
	}
	if c.MemoryMB < 8 || c.MemoryMB > 256 {
		errs = append(errs, errors.New("lua: memory limit must be between 8 and 256 MiB"))
	}
	if c.QueueSize < 1 || c.QueueSize > MaxQueueSize {
		errs = append(errs, fmt.Errorf("lua: queue size must be between 1 and %d", MaxQueueSize))
	}
	if c.MaxScripts < 1 || c.MaxScripts > MaxScripts {
		errs = append(errs, fmt.Errorf("lua: max scripts must be between 1 and %d", MaxScripts))
	}
	if c.StorageBytes < 1024 || c.StorageBytes > MaxStorageBytes {
		errs = append(errs, fmt.Errorf("lua: storage bytes must be between 1024 and %d", MaxStorageBytes))
	}
	return errors.Join(errs...)
}

// Script is one enabled script loaded into the runtime.
type Script struct {
	ID           string
	Name         string
	Source       string
	OwnerID      string
	Capabilities []string
	Enabled      bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Hooks        map[string]bool
	Commands     []string
	LoadError    string
}

// Has reports whether the script manifest grants a capability.
func (s Script) Has(capability string) bool {
	for _, candidate := range s.Capabilities {
		if candidate == capability {
			return true
		}
	}
	return false
}

// MessageEvent is the Lua view of a committed message.
type MessageEvent struct {
	ID         string  `json:"id"`
	ChannelID  string  `json:"channel_id"`
	AuthorID   string  `json:"author_id"`
	AuthorName string  `json:"author_name"`
	Content    string  `json:"content"`
	ReplyTo    *string `json:"reply_to"`
	CreatedAt  string  `json:"created_at"`
	EditedAt   *string `json:"edited_at"`
}

// MemberEvent is the Lua view of a member join or leave.
type MemberEvent struct {
	UserID      string   `json:"user_id"`
	DisplayName string   `json:"display_name"`
	Nickname    *string  `json:"nickname"`
	JoinedAt    string   `json:"joined_at"`
	IsOwner     bool     `json:"is_owner"`
	Roles       []string `json:"roles"`
}

// VoiceEvent is the Lua view of a voice roster change.
type VoiceEvent struct {
	ChannelID string          `json:"channel_id"`
	State     json.RawMessage `json:"state"`
}

// Command is one registered script command.
type Command struct {
	Name        string
	Description string
	ScriptID    string
}

// ValidateName checks a script or command name.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("must match ^[a-z][a-z0-9_-]{0,%d}$", MaxNameLength-1)
	}
	return nil
}

// ValidateSource checks framing constraints before a script is stored.
func ValidateSource(source string) error {
	if strings.TrimSpace(source) == "" {
		return errors.New("source must not be empty")
	}
	if len(source) > MaxSourceBytes {
		return fmt.Errorf("source must be at most %d bytes", MaxSourceBytes)
	}
	if !utf8.ValidString(source) {
		return errors.New("source must be valid UTF-8")
	}
	if strings.ContainsRune(source, 0) {
		return errors.New("source must not contain NUL bytes")
	}
	return nil
}

// NormalizeCapabilities validates, de-duplicates, and sorts a manifest.
func NormalizeCapabilities(capabilities []string) ([]string, error) {
	seen := make(map[string]struct{}, len(capabilities))
	result := make([]string, 0, len(capabilities))
	for _, raw := range capabilities {
		capability := strings.TrimSpace(raw)
		if capability == "" {
			continue
		}
		if !knownCapability(capability) {
			return nil, fmt.Errorf("unknown capability %q", capability)
		}
		if _, ok := seen[capability]; ok {
			continue
		}
		seen[capability] = struct{}{}
		result = append(result, capability)
	}
	sort.Strings(result)
	return result, nil
}

// ParseCapabilities decodes a stored capability manifest.
func ParseCapabilities(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var capabilities []string
	if err := json.Unmarshal([]byte(raw), &capabilities); err != nil {
		return nil, fmt.Errorf("parse capabilities: %w", err)
	}
	return NormalizeCapabilities(capabilities)
}

// MarshalCapabilities encodes a canonical manifest.
func MarshalCapabilities(capabilities []string) (string, error) {
	normalized, err := NormalizeCapabilities(capabilities)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("marshal capabilities: %w", err)
	}
	return string(raw), nil
}

// HookCapability returns the capability required to receive a hook.
func HookCapability(hook string) (string, bool) {
	switch hook {
	case HookMessage, HookCommand:
		return CapabilityMessagesRead, true
	case HookMemberJoin, HookMemberLeave:
		return CapabilityMembersRead, true
	case HookVoiceState:
		return CapabilityVoiceRead, true
	default:
		return "", false
	}
}

// ValidHook reports whether hook is a supported event hook.
func ValidHook(hook string) bool {
	_, ok := HookCapability(hook)
	return ok
}

// ValidateStorageKey checks a persistent storage key.
func ValidateStorageKey(key string) error {
	if !storageKeyPattern.MatchString(key) {
		return fmt.Errorf("must match ^[A-Za-z0-9][A-Za-z0-9._:-]{0,%d}$", MaxStorageKeyBytes-1)
	}
	return nil
}

// ValidateLogLevel checks a stored log level.
func ValidateLogLevel(level string) error {
	switch level {
	case "debug", "info", "warn", "error":
		return nil
	default:
		return fmt.Errorf("level must be debug, info, warn, or error")
	}
}

// TruncateLog bounds one log line to the stored maximum.
func TruncateLog(message string) string {
	if len(message) <= MaxLogMessageBytes {
		return message
	}
	cut := MaxLogMessageBytes
	for cut > 0 && !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut]
}

func knownCapability(capability string) bool {
	switch capability {
	case CapabilityMessagesSend, CapabilityMessagesRead, CapabilityMembersRead,
		CapabilityVoiceRead, CapabilityStorage:
		return true
	default:
		return false
	}
}
