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

package auth

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/nestkey"
)

const (
	accessTokenType = "JWT"
	accessAlgorithm = "EdDSA"
	maxTokenLength  = 4096
	maxClockSkew    = 60 * time.Second
)

type tokenHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
}

type accessClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Family    string `json:"fam"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

func signAccessToken(key *nestkey.Keypair, claims accessClaims) (string, error) {
	header, err := json.Marshal(tokenHeader{Algorithm: accessAlgorithm, Type: accessTokenType})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	encodedHeader := base64.RawURLEncoding.EncodeToString(header)
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	signingInput := encodedHeader + "." + encodedPayload
	signature := key.Sign([]byte(signingInput))

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func parseAccessToken(key *nestkey.Keypair, raw, issuer string, now time.Time) (accessClaims, error) {
	if raw == "" || len(raw) > maxTokenLength {
		return accessClaims{}, ErrUnauthorized
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return accessClaims{}, ErrUnauthorized
	}

	headerBytes, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return accessClaims{}, ErrUnauthorized
	}
	var header tokenHeader
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return accessClaims{}, ErrUnauthorized
	}
	if header.Algorithm != accessAlgorithm || header.Type != accessTokenType {
		return accessClaims{}, ErrUnauthorized
	}

	signature, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(signature) != ed25519.SignatureSize {
		return accessClaims{}, ErrUnauthorized
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	if !ed25519.Verify(key.PublicKey(), signingInput, signature) {
		return accessClaims{}, ErrUnauthorized
	}

	payloadBytes, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return accessClaims{}, ErrUnauthorized
	}
	decoder := json.NewDecoder(bytes.NewReader(payloadBytes))
	var claims accessClaims
	if err := decoder.Decode(&claims); err != nil {
		return accessClaims{}, ErrUnauthorized
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return accessClaims{}, ErrUnauthorized
	}

	if claims.Issuer != issuer || claims.Subject == "" || claims.Family == "" {
		return accessClaims{}, ErrUnauthorized
	}
	if claims.ExpiresAt <= 0 || claims.IssuedAt <= 0 {
		return accessClaims{}, ErrUnauthorized
	}
	if now.Unix() >= claims.ExpiresAt {
		return accessClaims{}, ErrTokenExpired
	}
	if time.Unix(claims.IssuedAt, 0).After(now.Add(maxClockSkew)) {
		return accessClaims{}, ErrUnauthorized
	}
	return claims, nil
}
