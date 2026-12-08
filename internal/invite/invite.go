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

// Package invite generates and hashes opaque invite codes. The protocol does
// not define a code format; codes are 24 random bytes encoded as base64url and
// only their SHA-256 hash is persisted.
package invite

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

const codeBytes = 24

// Generate returns a fresh 32-character base64url invite code.
func Generate() (string, error) {
	raw := make([]byte, codeBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate invite code: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Normalize trims surrounding whitespace from a presented code.
func Normalize(code string) string {
	return strings.TrimSpace(code)
}

// Hash returns the SHA-256 digest stored for a code. It normalizes the input so
// creation and redemption always agree.
func Hash(code string) []byte {
	sum := sha256.Sum256([]byte(Normalize(code)))
	return sum[:]
}
