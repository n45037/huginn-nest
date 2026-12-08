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

func startFiberServer(t *testing.T, env *authTestEnv) string {
	t.Helper()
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
	return "ws://" + listener.Addr().String() + "/gateway/v1"
}

func dialGateway(t *testing.T, env *authTestEnv, token string) (*websocket.Conn, gatewayReady) {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(startFiberServer(t, env), nil)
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
			"token":           token,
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
	return conn, ready
}

func TestGatewayRouteWithRealAuth(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")
	_, ready := dialGateway(t, env, pair.AccessToken)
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

func readGatewayEvent(t *testing.T, conn *websocket.Conn, want string) json.RawMessage {
	t.Helper()
	for {
		message := readGatewayMessage(t, conn)
		switch message.Op {
		case "HEARTBEAT":
			continue
		case "DISPATCH":
			var payload struct {
				Event string          `json:"event"`
				Data  json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(message.D, &payload); err != nil {
				t.Fatalf("decode dispatch: %v", err)
			}
			if payload.Event == want {
				return payload.Data
			}
		default:
			t.Fatalf("unexpected op = %q", message.Op)
		}
	}
}

func TestMessageEventsOverGateway(t *testing.T) {
	env := newAuthTestEnv(t, true)
	pair := env.register(t, "ada")
	channelID := newMessageChannelHTTP(t, env, pair.AccessToken)
	conn, _ := dialGateway(t, env, pair.AccessToken)

	resp := sendMessageHTTP(t, env, pair.AccessToken, channelID, map[string]any{
		"content": "event message",
		"nonce":   "nonce-http-event-0001",
	})
	message := decodeMessage(t, resp, fiber.StatusCreated)

	eventData := readGatewayEvent(t, conn, "message.create")
	var created messageResponse
	if err := json.Unmarshal(eventData, &created); err != nil {
		t.Fatalf("decode message.create: %v", err)
	}
	if created.ID != message.ID || created.Content != message.Content || created.ChannelID != channelID {
		t.Fatalf("message.create = %+v, want %+v", created, message)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/channels/"+channelID+"/messages/"+message.ID, map[string]any{
		"content": "event edited",
	}, pair.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("edit status = %d", resp.StatusCode)
	}
	edited := decodeBody[messageResponse](t, resp)

	eventData = readGatewayEvent(t, conn, "message.update")
	var updated messageResponse
	if err := json.Unmarshal(eventData, &updated); err != nil {
		t.Fatalf("decode message.update: %v", err)
	}
	if updated.ID != message.ID || updated.Content != "event edited" || updated.EditedAt == nil {
		t.Fatalf("message.update = %+v", updated)
	}
	if updated.EditedAt == nil || edited.EditedAt == nil {
		t.Fatal("edited_at missing")
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, pair.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	eventData = readGatewayEvent(t, conn, "message.delete")
	var deleted struct {
		ChannelID string `json:"channel_id"`
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(eventData, &deleted); err != nil {
		t.Fatalf("decode message.delete: %v", err)
	}
	if deleted.ChannelID != channelID || deleted.MessageID != message.ID {
		t.Fatalf("message.delete = %+v", deleted)
	}
}
