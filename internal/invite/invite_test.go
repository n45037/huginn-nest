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

package invite

import (
	"bytes"
	"strings"
	"testing"
)

func TestGenerateIsUniqueAndCanonical(t *testing.T) {
	seen := make(map[string]struct{})
	for i := 0; i < 64; i++ {
		code, err := Generate()
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(code) != 32 {
			t.Fatalf("code length = %d, want 32", len(code))
		}
		if strings.ContainsAny(code, "+/=") {
			t.Fatalf("code %q is not unpadded base64url", code)
		}
		if _, ok := seen[code]; ok {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = struct{}{}
	}
}

func TestHashNormalizesAndIsStable(t *testing.T) {
	code := "abcdefghijklmnopqrstuvwxyz012345"
	hash := Hash(code)
	if len(hash) != 32 {
		t.Fatalf("hash length = %d, want 32", len(hash))
	}
	if !bytes.Equal(hash, Hash("  "+code+"\n")) {
		t.Fatal("Hash did not normalize surrounding whitespace")
	}
	if bytes.Equal(hash, Hash(code+"x")) {
		t.Fatal("different codes produced the same hash")
	}
	if got := Normalize("  " + code + "  "); got != code {
		t.Fatalf("Normalize = %q, want %q", got, code)
	}
}
