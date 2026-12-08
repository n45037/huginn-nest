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

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fasthttp/websocket"

	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

var (
	gatewayTestNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	userA          = auth.Principal{
		User: store.User{
			ID:          "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
			DisplayName: "Ada",
			CreatedAt:   gatewayTestNow,
		},
		FamilyID: "fam_test_a",
	}
	userB = auth.Principal{
		User: store.User{
			ID:          "usr_01ARZ3NDEKTSV4RRFFQ69G5FAW",
			DisplayName: "Grace",
			CreatedAt:   gatewayTestNow,
		},
		FamilyID: "fam_test_b",
	}
)

type fakeAuthenticator struct {
	mu         sync.Mutex
	principals map[string]auth.Principal
	authErr    error
	checkErr   error
}

func newFakeAuthenticator(pairs map[string]auth.Principal) *fakeAuthenticator {
	return &fakeAuthenticator{principals: pairs}
}

func (f *fakeAuthenticator) Authenticate(_ context.Context, authorization, _ string) (auth.Principal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.authErr != nil {
		return auth.Principal{}, f.authErr
	}
	token := strings.TrimPrefix(authorization, "Bearer ")
	principal, ok := f.principals[token]
	if !ok {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return principal, nil
}

func (f *fakeAuthenticator) CheckSession(_ context.Context, userID, familyID string) (auth.Principal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.checkErr != nil {
		return auth.Principal{}, f.checkErr
	}
	for _, principal := range f.principals {
		if principal.User.ID == userID && principal.FamilyID == familyID {
			return principal, nil
		}
	}
	return auth.Principal{}, auth.ErrTokenRevoked
}

type gatewayTestEnv struct {
	hub    *Hub
	server *httptest.Server
	wsURL  string
	auth   *fakeAuthenticator
}

func newGatewayTestEnv(t *testing.T, authn *fakeAuthenticator, mutate func(*Config)) *gatewayTestEnv {
	t.Helper()
	cfg := Config{
		Version:           "1",
		HeartbeatInterval: time.Second,
		HeartbeatTimeout:  time.Second,
		IdentifyTimeout:   time.Second,
		ResumeWindow:      5 * time.Minute,
		MaxPayloadBytes:   1 << 20,
		Auth:              authn,
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:               func() time.Time { return gatewayTestNow },
	}
	if mutate != nil {
		mutate(&cfg)
	}
	hub, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/gateway/v1", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		hub.Serve(conn)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = hub.Shutdown(ctx)
		cancel()
		server.Close()
	})
	return &gatewayTestEnv{
		hub:    hub,
		server: server,
		wsURL:  "ws" + strings.TrimPrefix(server.URL, "http") + "/gateway/v1",
		auth:   authn,
	}
}

func (e *gatewayTestEnv) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(e.wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})
	return conn
}

type wsMessage struct {
	Op  string          `json:"op"`
	Seq uint64          `json:"seq"`
	D   json.RawMessage `json:"d"`
}

func readMessage(t *testing.T, conn *websocket.Conn) wsMessage {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	messageType, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if messageType != websocket.TextMessage {
		t.Fatalf("message type = %d", messageType)
	}
	var message wsMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatalf("decode message: %v", err)
	}
	return message
}

func readDispatch(t *testing.T, conn *websocket.Conn) (uint64, string, json.RawMessage) {
	t.Helper()
	for {
		message := readMessage(t, conn)
		switch message.Op {
		case opHeartbeat:
			continue
		case opDispatch:
			var data dispatchData
			if err := json.Unmarshal(message.D, &data); err != nil {
				t.Fatalf("decode dispatch: %v", err)
			}
			return message.Seq, data.Event, data.Data
		default:
			t.Fatalf("unexpected op = %q", message.Op)
		}
	}
}

func sendIdentify(t *testing.T, conn *websocket.Conn, token, version, resume string) {
	t.Helper()
	data := map[string]any{
		"token":           token,
		"gateway_version": version,
	}
	if resume != "" {
		data["resume_token"] = resume
	}
	raw, err := json.Marshal(map[string]any{"op": opIdentify, "d": data})
	if err != nil {
		t.Fatalf("marshal identify: %v", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write identify: %v", err)
	}
}

type readyEnvelope struct {
	GatewayVersion      string      `json:"gateway_version"`
	SessionID           string      `json:"session_id"`
	Resumed             bool        `json:"resumed"`
	ResumeToken         string      `json:"resume_token"`
	ResumeExpiresAt     string      `json:"resume_expires_at"`
	HeartbeatIntervalMS int64       `json:"heartbeat_interval_ms"`
	HeartbeatTimeoutMS  int64       `json:"heartbeat_timeout_ms"`
	LastSeq             uint64      `json:"last_seq"`
	User                userSummary `json:"user"`
}

func readHello(t *testing.T, conn *websocket.Conn) helloData {
	t.Helper()
	message := readMessage(t, conn)
	if message.Op != opHello {
		t.Fatalf("first op = %q, want HELLO", message.Op)
	}
	var data helloData
	if err := json.Unmarshal(message.D, &data); err != nil {
		t.Fatalf("decode HELLO: %v", err)
	}
	return data
}

func readReady(t *testing.T, conn *websocket.Conn) readyEnvelope {
	t.Helper()
	message := readMessage(t, conn)
	if message.Op != opReady {
		t.Fatalf("op = %q, want READY", message.Op)
	}
	var data readyEnvelope
	if err := json.Unmarshal(message.D, &data); err != nil {
		t.Fatalf("decode READY: %v", err)
	}
	return data
}

func readCloseCode(t *testing.T, conn *websocket.Conn) int {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		var closeErr *websocket.CloseError
		if errors.As(err, &closeErr) {
			return closeErr.Code
		}
		t.Fatalf("read close: %v", err)
	}
}

func TestHelloIdentifyReadyAndDispatch(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), nil)
	conn := env.dial(t)

	hello := readHello(t, conn)
	if hello.GatewayVersion != "1" {
		t.Errorf("gateway_version = %q", hello.GatewayVersion)
	}
	if hello.HeartbeatIntervalMS != 1000 || hello.HeartbeatTimeoutMS != 1000 {
		t.Errorf("heartbeats = %d/%d", hello.HeartbeatIntervalMS, hello.HeartbeatTimeoutMS)
	}
	if hello.ResumeWindowMS != (5 * time.Minute).Milliseconds() {
		t.Errorf("resume_window_ms = %d", hello.ResumeWindowMS)
	}
	if hello.MaxPayloadBytes != 1<<20 {
		t.Errorf("max_payload_bytes = %d", hello.MaxPayloadBytes)
	}
	if _, err := protocol.ParseTimestamp(hello.ServerTime); err != nil {
		t.Errorf("server_time = %q: %v", hello.ServerTime, err)
	}

	sendIdentify(t, conn, "test-token-1234567890", "1", "")
	ready := readReady(t, conn)
	if ready.GatewayVersion != "1" || ready.Resumed || ready.LastSeq != 0 {
		t.Fatalf("READY = %+v", ready)
	}
	if ready.SessionID == "" || len(ready.SessionID) < 16 {
		t.Errorf("session_id = %q", ready.SessionID)
	}
	if ready.User.ID != userA.User.ID || ready.User.DisplayName != "Ada" {
		t.Errorf("user = %+v", ready.User)
	}
	if ready.ResumeToken == "" {
		t.Error("resume token is empty")
	}
	if _, err := protocol.ParseTimestamp(ready.ResumeExpiresAt); err != nil {
		t.Errorf("resume_expires_at = %q: %v", ready.ResumeExpiresAt, err)
	}

	// Presence for the newly connected user is the first dispatch.
	seq, event, data := readDispatch(t, conn)
	if event != eventPresenceUpdate {
		t.Fatalf("event = %q, want presence.update", event)
	}
	var presence presenceData
	if err := json.Unmarshal(data, &presence); err != nil {
		t.Fatalf("decode presence: %v", err)
	}
	if presence.UserID != userA.User.ID || presence.Status != statusOnline {
		t.Fatalf("presence = %+v", presence)
	}
	if seq != 1 {
		t.Errorf("presence seq = %d, want 1", seq)
	}

	if err := env.hub.Publish("test.created", map[string]string{"value": "one"}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	seq, event, data = readDispatch(t, conn)
	if event != "test.created" || seq != 2 {
		t.Fatalf("dispatch = %d %q %s", seq, event, data)
	}
	var payload map[string]string
	if err := json.Unmarshal(data, &payload); err != nil || payload["value"] != "one" {
		t.Fatalf("payload = %s, %v", data, err)
	}

	// Acknowledge the event and close cleanly.
	ack := map[string]any{"op": opHeartbeat, "d": map[string]any{"ack_seq": seq}}
	raw, _ := json.Marshal(ack)
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
}

func TestIdentifyVersionAndTokenFailures(t *testing.T) {
	tests := []struct {
		name      string
		version   string
		token     string
		authErr   error
		wantClose int
	}{
		{name: "unsupported version", version: "2", token: "test-token-1234567890", wantClose: closeUnsupportedVersion},
		{name: "invalid token", version: "1", token: "wrong-token-12345678", wantClose: closeUnauthorized},
		{name: "forbidden user", version: "1", token: "test-token-1234567890", authErr: auth.ErrForbidden, wantClose: closeForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authn := newFakeAuthenticator(map[string]auth.Principal{"test-token-1234567890": userA})
			authn.authErr = tt.authErr
			env := newGatewayTestEnv(t, authn, nil)
			conn := env.dial(t)
			readHello(t, conn)
			sendIdentify(t, conn, tt.token, tt.version, "")
			if got := readCloseCode(t, conn); got != tt.wantClose {
				t.Fatalf("close code = %d, want %d", got, tt.wantClose)
			}
		})
	}
}

func TestIdentifyTimeout(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(nil), func(cfg *Config) {
		cfg.IdentifyTimeout = 200 * time.Millisecond
	})
	conn := env.dial(t)
	readHello(t, conn)
	if got := readCloseCode(t, conn); got != closeIdentifyTimeout {
		t.Fatalf("close code = %d, want %d", got, closeIdentifyTimeout)
	}
}

func TestUnknownClientOpcode(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), nil)
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentify(t, conn, "test-token-1234567890", "1", "")
	readReady(t, conn)
	raw, _ := json.Marshal(map[string]string{"op": "NOT_REAL"})
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := readCloseCode(t, conn); got != closeInvalidPayload {
		t.Fatalf("close code = %d, want %d", got, closeInvalidPayload)
	}
}

func TestHeartbeatTimeoutAndRateLimit(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
			"test-token-1234567890": userA,
		}), nil)
		conn := env.dial(t)
		readHello(t, conn)
		sendIdentify(t, conn, "test-token-1234567890", "1", "")
		readReady(t, conn)
		if got := readCloseCode(t, conn); got != closeHeartbeatTimeout {
			t.Fatalf("close code = %d, want %d", got, closeHeartbeatTimeout)
		}
	})

	t.Run("rate limit", func(t *testing.T) {
		env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
			"test-token-1234567890": userA,
		}), nil)
		conn := env.dial(t)
		readHello(t, conn)
		sendIdentify(t, conn, "test-token-1234567890", "1", "")
		readReady(t, conn)

		ack := map[string]any{"op": opHeartbeat, "d": map[string]any{"ack_seq": 0}}
		raw, _ := json.Marshal(ack)
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			t.Fatalf("first heartbeat: %v", err)
		}
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			t.Fatalf("second heartbeat: %v", err)
		}
		if got := readCloseCode(t, conn); got != closeRateLimited {
			t.Fatalf("close code = %d, want %d", got, closeRateLimited)
		}
	})
}

func TestResumeReplaysMissedEvents(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), nil)
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentify(t, conn, "test-token-1234567890", "1", "")
	ready := readReady(t, conn)

	_, event, _ := readDispatch(t, conn)
	if event != eventPresenceUpdate {
		t.Fatalf("first event = %q", event)
	}
	if err := env.hub.Publish("test.created", map[string]string{"value": "one"}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	seq, _, _ := readDispatch(t, conn)

	ack := map[string]any{"op": opHeartbeat, "d": map[string]any{"ack_seq": seq}}
	raw, _ := json.Marshal(ack)
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}
	waitFor(t, func() bool {
		env.hub.mu.Lock()
		defer env.hub.mu.Unlock()
		stream := env.hub.users[userA.User.ID]
		if stream == nil {
			return false
		}
		for session := range stream.sessions {
			if session.ackSeq == seq {
				return true
			}
		}
		return false
	})
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))

	waitFor(t, func() bool {
		env.hub.mu.Lock()
		defer env.hub.mu.Unlock()
		stream := env.hub.users[userA.User.ID]
		return stream != nil && !stream.online
	})

	conn2 := env.dial(t)
	readHello(t, conn2)
	sendIdentify(t, conn2, "test-token-1234567890", "1", ready.ResumeToken)
	resumed := readReady(t, conn2)
	if !resumed.Resumed {
		t.Fatalf("resume was rejected: %+v", resumed)
	}
	if resumed.LastSeq < seq {
		t.Fatalf("last_seq = %d, want at least %d", resumed.LastSeq, seq)
	}
	replaySeq, replayEvent, _ := readDispatch(t, conn2)
	if replaySeq <= seq || replayEvent != eventPresenceUpdate {
		t.Fatalf("replay = %d %q", replaySeq, replayEvent)
	}

	// The same resume token is single-use.
	conn3 := env.dial(t)
	readHello(t, conn3)
	sendIdentify(t, conn3, "test-token-1234567890", "1", ready.ResumeToken)
	if resumedAgain := readReady(t, conn3); resumedAgain.Resumed {
		t.Fatal("consumed resume token was accepted twice")
	}
}

func TestShutdownClosesSessions(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), nil)
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentify(t, conn, "test-token-1234567890", "1", "")
	readReady(t, conn)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = env.hub.Shutdown(ctx)
	}()
	if got := readCloseCode(t, conn); got != closeShuttingDown {
		t.Fatalf("close code = %d, want %d", got, closeShuttingDown)
	}
}

func TestPresenceAcrossTwoUsers(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"token-a-1234567890": userA,
		"token-b-1234567890": userB,
	}), nil)

	connA := env.dial(t)
	readHello(t, connA)
	sendIdentify(t, connA, "token-a-1234567890", "1", "")
	readReady(t, connA)
	readDispatch(t, connA) // A online

	connB := env.dial(t)
	readHello(t, connB)
	sendIdentify(t, connB, "token-b-1234567890", "1", "")
	readReady(t, connB)

	// B receives its own online event and then A's snapshot.
	seen := map[string]string{}
	for len(seen) < 2 {
		_, event, data := readDispatch(t, connB)
		if event != eventPresenceUpdate {
			continue
		}
		var presence presenceData
		if err := json.Unmarshal(data, &presence); err != nil {
			t.Fatalf("decode presence: %v", err)
		}
		seen[presence.UserID] = presence.Status
	}
	if seen[userA.User.ID] != statusOnline || seen[userB.User.ID] != statusOnline {
		t.Fatalf("presence = %+v", seen)
	}

	// A sees B online.
	_, event, data := readDispatch(t, connA)
	if event != eventPresenceUpdate {
		t.Fatalf("A event = %q", event)
	}
	var presence presenceData
	if err := json.Unmarshal(data, &presence); err != nil {
		t.Fatalf("decode presence: %v", err)
	}
	if presence.UserID != userB.User.ID || presence.Status != statusOnline {
		t.Fatalf("A presence = %+v", presence)
	}

	_ = connB.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	_, event, data = readDispatch(t, connA)
	if event != eventPresenceUpdate {
		t.Fatalf("A offline event = %q", event)
	}
	if err := json.Unmarshal(data, &presence); err != nil {
		t.Fatalf("decode offline: %v", err)
	}
	if presence.UserID != userB.User.ID || presence.Status != statusOffline {
		t.Fatalf("offline presence = %+v", presence)
	}
}

func TestConnectionRateLimit(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(nil), func(cfg *Config) {
		cfg.ConnectionRatePerMinute = 2
	})
	if allowed, _ := env.hub.AllowConnection("192.0.2.1"); !allowed {
		t.Fatal("first connection was limited")
	}
	if allowed, _ := env.hub.AllowConnection("192.0.2.1"); !allowed {
		t.Fatal("second connection was limited")
	}
	allowed, retry := env.hub.AllowConnection("192.0.2.1")
	if allowed || retry < 1 {
		t.Fatalf("third connection = %v retry=%d, want limited", allowed, retry)
	}
	if allowed, _ := env.hub.AllowConnection("192.0.2.2"); !allowed {
		t.Fatal("a different source was limited")
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met before the deadline")
}
