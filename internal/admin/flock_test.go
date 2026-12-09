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

package admin

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/huginn/huginn-nest/internal/flock"
)

type testFlockSigner struct {
	private ed25519.PrivateKey
	public  ed25519.PublicKey
}

func newTestFlockSigner(t *testing.T) *testFlockSigner {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return &testFlockSigner{private: private, public: public}
}

func (s *testFlockSigner) Sign(message []byte) []byte {
	return ed25519.Sign(s.private, message)
}

func (s *testFlockSigner) PublicKeyBase64() string {
	return base64.RawURLEncoding.EncodeToString(s.public)
}

func TestFlockPageIsPrivateListenerOnly(t *testing.T) {
	service, err := flock.New(flock.Config{
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		PublicURL: "https://nest.example.test",
		Signer:    newTestFlockSigner(t),
	})
	if err != nil {
		t.Fatalf("flock.New: %v", err)
	}
	app := New(Options{
		Token:     "operator-token-0123456789",
		Flock:     service,
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		PublicURL: "https://nest.example.test",
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/flock", nil))
	if err != nil {
		t.Fatalf("GET /flock: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("GET /flock status = %d", resp.StatusCode)
	}
	body := new(bytes.Buffer)
	if _, err := body.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read page: %v", err)
	}
	if !strings.Contains(body.String(), "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV") {
		t.Fatal("page does not include the nest ID")
	}

	raw, _ := json.Marshal(map[string]string{"url": "https://flock.example.test"})
	req := httptest.NewRequest("POST", "/flock/register", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	unauthorized, err := app.Test(req)
	if err != nil {
		t.Fatalf("POST /flock/register: %v", err)
	}
	if unauthorized.StatusCode != 401 {
		t.Fatalf("unauthenticated register status = %d", unauthorized.StatusCode)
	}
}

func TestFlockHandlersRejectMissingURL(t *testing.T) {
	service, err := flock.New(flock.Config{
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		PublicURL: "https://nest.example.test",
		Signer:    newTestFlockSigner(t),
	})
	if err != nil {
		t.Fatalf("flock.New: %v", err)
	}
	app := New(Options{
		Flock:     service,
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		PublicURL: "https://nest.example.test",
	})
	req := httptest.NewRequest("POST", "/flock/register", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("POST /flock/register: %v", err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("missing URL status = %d, want 400", resp.StatusCode)
	}
}
