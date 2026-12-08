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

package id

import (
	"strings"
	"testing"
)

func TestNew(t *testing.T) {
	first, err := New("nst")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	second, err := New("nst")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if !strings.HasPrefix(first, "nst_") {
		t.Errorf("id = %q, want nst_ prefix", first)
	}
	if len(first) != len("nst_")+26 {
		t.Errorf("id length = %d, want %d", len(first), len("nst_")+26)
	}
	if first == second {
		t.Errorf("generated duplicate ids: %q", first)
	}
}

func TestNewRejectsInvalidPrefix(t *testing.T) {
	for _, prefix := range []string{"", "nst_id", "nst id"} {
		if _, err := New(prefix); err == nil {
			t.Errorf("New(%q) succeeded, want error", prefix)
		}
	}
}
