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

package version

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpecVersionMatchesRepository(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "SPEC_VERSION"))
	if err != nil {
		t.Fatalf("read SPEC_VERSION: %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != SpecVersion {
		t.Fatalf("SPEC_VERSION = %q, version.SpecVersion = %q", got, SpecVersion)
	}
}

func TestGatewayVersionIsNumeric(t *testing.T) {
	t.Parallel()

	for _, r := range GatewayVersion {
		if r < '0' || r > '9' {
			t.Fatalf("GatewayVersion = %q, want a bare numeric protocol version", GatewayVersion)
		}
	}
}
