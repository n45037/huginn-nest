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

package http

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
)

type gatewayMessage struct {
	Op string          `json:"op"`
	D  json.RawMessage `json:"d"`
}

type gatewayReady struct {
	SessionID   string `json:"session_id"`
	Resumed     bool   `json:"resumed"`
	ResumeToken string `json:"resume_token"`
	LastSeq     uint64 `json:"last_seq"`
	User        struct {
		ID string `json:"id"`
	} `json:"user"`
}

func readGatewayMessage(t *testing.T, conn *websocket.Conn) gatewayMessage {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	messageType, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if messageType != websocket.TextMessage {
		t.Fatalf("message type = %d", messageType)
	}
	var message gatewayMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return message
}

func TestGatewayRouteWithRealAuth(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_ = env.app.Listener(listener, fiber.ListenConfig{
			GracefulContext:       ctx,
			DisableStartupMessage: true,
		})
	}()
	t.Cleanup(func() {
		cancel()
		_ = env.app.ShutdownWithTimeout(time.Second)
	})

	wsURL := "ws://" + listener.Addr().String() + "/gateway/v1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})

	hello := readGatewayMessage(t, conn)
	if hello.Op != "HELLO" {
		t.Fatalf("first op = %q", hello.Op)
	}

	identify, _ := json.Marshal(map[string]any{
		"op": "IDENTIFY",
		"d": map[string]string{
			"token":           pair.AccessToken,
			"gateway_version": "1",
		},
	})
	if err := conn.WriteMessage(websocket.TextMessage, identify); err != nil {
		t.Fatalf("write identify: %v", err)
	}

	readyMessage := readGatewayMessage(t, conn)
	if readyMessage.Op != "READY" {
		t.Fatalf("op = %q, want READY", readyMessage.Op)
	}
	var ready gatewayReady
	if err := json.Unmarshal(readyMessage.D, &ready); err != nil {
		t.Fatalf("decode READY: %v", err)
	}
	if ready.User.ID != pair.User.ID {
		t.Errorf("ready user = %q, want %q", ready.User.ID, pair.User.ID)
	}
	if ready.SessionID == "" || ready.ResumeToken == "" {
		t.Errorf("READY = %+v", ready)
	}
	if ready.Resumed || ready.LastSeq != 0 {
		t.Errorf("READY resume state = %+v", ready)
	}
}
