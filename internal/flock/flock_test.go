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

package flock

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testSigner struct {
	public  ed25519.PublicKey
	private ed25519.PrivateKey
}

func newTestSigner(t *testing.T) *testSigner {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return &testSigner{public: public, private: private}
}

func (s *testSigner) Sign(message []byte) []byte {
	return ed25519.Sign(s.private, message)
}

func (s *testSigner) PublicKeyBase64() string {
	return base64.RawURLEncoding.EncodeToString(s.public)
}

func TestRegisterUpdateDeleteAndStatus(t *testing.T) {
	signer := newTestSigner(t)
	nestID := "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	publicURL := "https://nest.example.test"
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	challenge := strings.Repeat("A", 43)

	var actions []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/.well-known/huginn-flock.json":
			writeTestJSON(t, w, http.StatusOK, map[string]any{
				"spec_version": "1.0.0-rc.2",
				"api": map[string]any{
					"versions": []string{"v1"},
					"base_url": server.URL + "/api/v1",
				},
			})
		case r.URL.Path == "/api/v1/challenges":
			var request challengeRequest
			decodeTestJSON(t, r, &request)
			writeTestJSON(t, w, http.StatusCreated, map[string]any{
				"nest_id":    request.NestID,
				"action":     request.Action,
				"url":        request.URL,
				"challenge":  challenge,
				"expires_at": "2026-12-09T12:05:00.000Z",
			})
		case r.URL.Path == "/api/v1/nests" && r.Method == http.MethodPost:
			verifySignedAction(t, r, signer, nestID, publicURL, "register", challenge, now)
			actions = append(actions, "register")
			writeTestJSON(t, w, http.StatusCreated, map[string]any{"nest_id": nestID})
		case r.URL.Path == "/api/v1/nests/"+nestID && r.Method == http.MethodPut:
			verifySignedAction(t, r, signer, nestID, publicURL, "update", challenge, now)
			actions = append(actions, "update")
			writeTestJSON(t, w, http.StatusOK, map[string]any{"nest_id": nestID})
		case r.URL.Path == "/api/v1/nests/"+nestID && r.Method == http.MethodDelete:
			verifySignedAction(t, r, signer, nestID, publicURL, "delete", challenge, now)
			actions = append(actions, "delete")
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v1/nests/"+nestID && r.Method == http.MethodGet:
			if len(actions) == 0 {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"missing","details":null,"request_id":"req"}}`))
				return
			}
			writeTestJSON(t, w, http.StatusOK, map[string]any{
				"nest_id":      nestID,
				"url":          publicURL,
				"name":         "Test Nest",
				"status":       "listed",
				"verified_at":  "2026-12-09T12:00:00.000Z",
				"last_seen_at": "2026-12-09T12:00:00.000Z",
			})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	service, err := New(Config{
		NestID:    nestID,
		PublicURL: publicURL,
		Signer:    signer,
		AllowHTTP: true,
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	registered, err := service.Register(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !registered.Found || registered.Listing == nil || registered.Listing.Status != "listed" {
		t.Fatalf("Register result = %+v", registered)
	}
	if _, err := service.Update(context.Background(), server.URL); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := service.Delete(context.Background(), server.URL); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := strings.Join(actions, ","); got != "register,update,delete" {
		t.Fatalf("actions = %q", got)
	}
}

func TestStatusMissingIsNotAnError(t *testing.T) {
	signer := newTestSigner(t)
	nestID := "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/huginn-flock.json" {
			writeTestJSON(t, w, http.StatusOK, map[string]any{
				"spec_version": "1.0.0-rc.2",
				"api":          map[string]any{"versions": []string{"v1"}, "base_url": server.URL + "/api/v1"},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"missing","details":null,"request_id":"req"}}`))
	}))
	defer server.Close()

	service, err := New(Config{NestID: nestID, PublicURL: "https://nest.example.test", Signer: signer, AllowHTTP: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	result, err := service.Status(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if result.Found {
		t.Fatalf("Status found = true, want false")
	}
}

func TestRejectsPlainHTTPOutsideLoopback(t *testing.T) {
	service, err := New(Config{NestID: "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV", PublicURL: "https://nest.example.test", Signer: newTestSigner(t), AllowHTTP: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := service.Status(context.Background(), "http://flock.example.test"); err == nil {
		t.Fatal("Status accepted non-loopback plain HTTP")
	}
}

func TestRejectsFlockOriginMismatch(t *testing.T) {
	signer := newTestSigner(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, http.StatusOK, map[string]any{
			"spec_version": "1.0.0-rc.2",
			"api":          map[string]any{"versions": []string{"v1"}, "base_url": "https://elsewhere.example.test/api/v1"},
		})
	}))
	defer server.Close()

	service, err := New(Config{NestID: "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV", PublicURL: "https://nest.example.test", Signer: signer, AllowHTTP: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := service.Status(context.Background(), server.URL); err == nil {
		t.Fatal("Status accepted a cross-origin api base_url")
	}
}

func verifySignedAction(t *testing.T, r *http.Request, signer *testSigner, nestID, publicURL, action, challenge string, now time.Time) {
	t.Helper()
	var body signedAction
	decodeTestJSON(t, r, &body)
	if body.NestID != nestID || body.Action != action || body.URL != publicURL || body.Challenge != challenge {
		t.Fatalf("signed action = %+v", body)
	}
	if body.PublicKey != signer.PublicKeyBase64() {
		t.Fatalf("public key = %q", body.PublicKey)
	}
	canonical := strings.Join([]string{
		canonicalPrefix,
		action,
		nestID,
		publicURL,
		challenge,
		now.UTC().Format(timestampLayout),
	}, "\n")
	signature, err := base64.RawURLEncoding.DecodeString(body.Signature)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	if !ed25519.Verify(signer.public, []byte(canonical), signature) {
		t.Fatalf("signature did not verify over %q", canonical)
	}
}

func writeTestJSON(t *testing.T, w http.ResponseWriter, status int, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

func decodeTestJSON(t *testing.T, r *http.Request, value any) {
	t.Helper()
	if err := json.NewDecoder(r.Body).Decode(value); err != nil {
		t.Fatalf("decode request: %v", err)
	}
}
