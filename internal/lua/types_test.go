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
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateName(t *testing.T) {
	valid := []string{"welcome", "a", "my-script_2", strings.Repeat("a", MaxNameLength)}
	for _, name := range valid {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v", name, err)
		}
	}
	invalid := []string{"", "Welcome", "1script", "-script", strings.Repeat("a", MaxNameLength+1), "s cript"}
	for _, name := range invalid {
		if err := ValidateName(name); err == nil {
			t.Errorf("ValidateName(%q) succeeded", name)
		}
	}
}

func TestCapabilities(t *testing.T) {
	normalized, err := NormalizeCapabilities([]string{
		"storage", CapabilityMessagesRead, "storage", " ",
	})
	if err != nil {
		t.Fatalf("NormalizeCapabilities: %v", err)
	}
	if got := strings.Join(normalized, ","); got != "messages.read,storage" {
		t.Fatalf("normalized = %q", got)
	}

	raw, err := MarshalCapabilities(normalized)
	if err != nil {
		t.Fatalf("MarshalCapabilities: %v", err)
	}
	parsed, err := ParseCapabilities(raw)
	if err != nil {
		t.Fatalf("ParseCapabilities: %v", err)
	}
	if strings.Join(parsed, ",") != "messages.read,storage" {
		t.Fatalf("parsed = %v", parsed)
	}

	if _, err := NormalizeCapabilities([]string{"filesystem"}); err == nil {
		t.Fatal("unknown capability accepted")
	}
	if _, err := ParseCapabilities(`{"bad":true}`); err == nil {
		t.Fatal("invalid manifest accepted")
	}
}

func TestValidationHelpers(t *testing.T) {
	if err := ValidateSource("print('hello')"); err != nil {
		t.Fatalf("ValidateSource: %v", err)
	}
	if err := ValidateSource(" \n\t"); err == nil {
		t.Fatal("empty source accepted")
	}
	if err := ValidateSource(strings.Repeat("a", MaxSourceBytes+1)); err == nil {
		t.Fatal("oversized source accepted")
	}
	if err := ValidateSource("a\x00b"); err == nil {
		t.Fatal("NUL source accepted")
	}
	if err := ValidateStorageKey("counter"); err != nil {
		t.Fatalf("ValidateStorageKey: %v", err)
	}
	if err := ValidateStorageKey("-bad"); err == nil {
		t.Fatal("invalid storage key accepted")
	}
	for _, level := range []string{"debug", "info", "warn", "error"} {
		if err := ValidateLogLevel(level); err != nil {
			t.Errorf("ValidateLogLevel(%q) = %v", level, err)
		}
	}
	if err := ValidateLogLevel("trace"); err == nil {
		t.Fatal("unknown log level accepted")
	}

	long := strings.Repeat("h", MaxLogMessageBytes+10)
	if got := TruncateLog(long); len(got) != MaxLogMessageBytes {
		t.Fatalf("TruncateLog length = %d", len(got))
	}
}

func TestConfigValidate(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config: %v", err)
	}
	bad := cfg
	bad.Timeout = 10 * time.Millisecond
	if err := bad.Validate(); err == nil {
		t.Fatal("short timeout accepted")
	}
	bad = cfg
	bad.MemoryMB = 2
	if err := bad.Validate(); err == nil {
		t.Fatal("small memory limit accepted")
	}
	bad = cfg
	bad.QueueSize = MaxQueueSize + 1
	if err := bad.Validate(); err == nil {
		t.Fatal("oversized queue accepted")
	}
	bad = cfg
	bad.StorageBytes = 10
	if err := bad.Validate(); err == nil {
		t.Fatal("tiny storage quota accepted")
	}
}

func TestHookCapability(t *testing.T) {
	cases := map[string]string{
		HookMessage:     CapabilityMessagesRead,
		HookCommand:     CapabilityMessagesRead,
		HookMemberJoin:  CapabilityMembersRead,
		HookMemberLeave: CapabilityMembersRead,
		HookVoiceState:  CapabilityVoiceRead,
	}
	for hook, want := range cases {
		got, ok := HookCapability(hook)
		if !ok || got != want {
			t.Errorf("HookCapability(%q) = %q, %v", hook, got, ok)
		}
	}
	if _, ok := HookCapability("on_ready"); ok {
		t.Fatal("unknown hook accepted")
	}
}

func TestErrorsAreDistinct(t *testing.T) {
	if errors.Is(ErrLimit, ErrCapability) || errors.Is(ErrConflict, ErrNotFound) {
		t.Fatal("sentinel errors collide")
	}
}
