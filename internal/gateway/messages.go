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
	"encoding/json"
	"regexp"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

const (
	opHello       = "HELLO"
	opIdentify    = "IDENTIFY"
	opReady       = "READY"
	opHeartbeat   = "HEARTBEAT"
	opDispatch    = "DISPATCH"
	opVoiceSignal = "VOICE_SIGNAL"
)

// Application close codes from the protocol error catalog.
const (
	closeInvalidPayload     = 4000
	closeUnsupportedVersion = 4001
	closeUnauthorized       = 4002
	closeForbidden          = 4003
	closeIdentifyTimeout    = 4004
	closeHeartbeatTimeout   = 4008
	closeRateLimited        = 4009
	closeSessionRevoked     = 4010
	closeShuttingDown       = 4011
	closeInternal           = 1011
)

const (
	eventPresenceUpdate = "presence.update"
	eventMemberAdd      = "member.add"
	statusOnline        = "online"
	statusOffline       = "offline"
)

var eventNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

type inboundMessage struct {
	Op string          `json:"op"`
	D  json.RawMessage `json:"d"`
}

type identifyData struct {
	Token          string   `json:"token"`
	GatewayVersion string   `json:"gateway_version"`
	Capabilities   []string `json:"capabilities"`
	ResumeToken    string   `json:"resume_token"`
}

type heartbeatData struct {
	Seq    *uint64 `json:"seq"`
	AckSeq *uint64 `json:"ack_seq"`
}

type helloPayload struct {
	Op string    `json:"op"`
	D  helloData `json:"d"`
}

type helloData struct {
	GatewayVersion      string `json:"gateway_version"`
	HeartbeatIntervalMS int64  `json:"heartbeat_interval_ms"`
	HeartbeatTimeoutMS  int64  `json:"heartbeat_timeout_ms"`
	MaxPayloadBytes     int64  `json:"max_payload_bytes"`
	ResumeWindowMS      int64  `json:"resume_window_ms"`
	ServerTime          string `json:"server_time"`
}

type readyPayload struct {
	Op string    `json:"op"`
	D  readyData `json:"d"`
}

type readyData struct {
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

type userSummary struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
	CreatedAt   string  `json:"created_at"`
}

type heartbeatPayload struct {
	Op string        `json:"op"`
	D  heartbeatData `json:"d"`
}

type dispatchPayload struct {
	Op  string       `json:"op"`
	Seq uint64       `json:"seq"`
	D   dispatchData `json:"d"`
}

type dispatchData struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

type presenceData struct {
	UserID string `json:"user_id"`
	Status string `json:"status"`
}

func helloMessage(cfg Config, now time.Time) helloPayload {
	return helloPayload{
		Op: opHello,
		D: helloData{
			GatewayVersion:      cfg.Version,
			HeartbeatIntervalMS: cfg.HeartbeatInterval.Milliseconds(),
			HeartbeatTimeoutMS:  cfg.HeartbeatTimeout.Milliseconds(),
			MaxPayloadBytes:     cfg.MaxPayloadBytes,
			ResumeWindowMS:      cfg.ResumeWindow.Milliseconds(),
			ServerTime:          protocol.FormatTimestamp(now),
		},
	}
}

func dispatchMessage(seq uint64, event string, data json.RawMessage) dispatchPayload {
	return dispatchPayload{
		Op:  opDispatch,
		Seq: seq,
		D:   dispatchData{Event: event, Data: data},
	}
}

func marshalPresence(userID, status string) (json.RawMessage, error) {
	return json.Marshal(presenceData{UserID: userID, Status: status})
}

func protocolTimestamp(value time.Time) string {
	return protocol.FormatTimestamp(value)
}
