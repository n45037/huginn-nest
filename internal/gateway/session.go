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
	"net"
	"runtime/debug"
	"sync"
	"time"

	"github.com/fasthttp/websocket"

	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/id"
)

const (
	sessionSendBuffer = 64
	writeTimeout      = 5 * time.Second
	closeWriteTimeout = time.Second
)

// Session is one authenticated (or identifying) gateway connection.
type Session struct {
	ID   string
	conn *websocket.Conn
	hub  *Hub

	send          chan []byte
	done          chan struct{}
	writerDone    chan struct{}
	heartbeatDone chan struct{}
	ackNotify     chan struct{}

	closeOnce   sync.Once
	closeCode   int
	closeReason string

	// Guarded by hub.mu after attach.
	userID              string
	familyID            string
	ackSeq              uint64
	resumeHash          [32]byte
	resumeSet           bool
	lastClientHeartbeat time.Time

	// mediaCapable is captured from IDENTIFY before the session is attached.
	mediaCapable bool
	// Voice signal budget is owned by the read loop.
	voiceTokens float64
	voiceLast   time.Time
}

func newSession(hub *Hub, conn *websocket.Conn) (*Session, error) {
	sessionID, err := id.New("gws")
	if err != nil {
		return nil, err
	}
	return &Session{
		ID:            sessionID,
		conn:          conn,
		hub:           hub,
		send:          make(chan []byte, sessionSendBuffer),
		done:          make(chan struct{}),
		writerDone:    make(chan struct{}),
		heartbeatDone: make(chan struct{}),
		ackNotify:     make(chan struct{}, 1),
	}, nil
}

// Serve runs the full lifecycle for one WebSocket connection.
func (h *Hub) Serve(conn *websocket.Conn) {
	session, err := newSession(h, conn)
	if err != nil {
		_ = conn.Close()
		return
	}

	h.wg.Add(1)
	defer h.wg.Done()

	heartbeatStarted := false
	defer func() {
		if heartbeatStarted {
			<-session.heartbeatDone
		}
	}()

	defer func() {
		if recovered := recover(); recovered != nil {
			h.logger.Error("gateway panic",
				"session_id", session.ID,
				"panic", recovered,
				"stack", string(debug.Stack()),
			)
			session.Close(closeInternal, "internal error")
		}
	}()

	if !h.register(session) {
		session.Close(closeShuttingDown, "gateway shutting down")
		_ = conn.Close()
		return
	}

	go session.writeLoop()
	defer func() {
		h.remove(session)
		session.Stop()
		<-session.writerDone
	}()

	conn.SetReadLimit(h.cfg.MaxPayloadBytes)
	if !session.enqueueJSON(helloMessage(h.cfg, h.now().UTC())) {
		return
	}

	_ = conn.SetReadDeadline(time.Now().Add(h.cfg.IdentifyTimeout))
	identify, code, reason := session.readIdentify()
	if code != 0 {
		session.Close(code, reason)
		return
	}

	principal, err := h.auth.Authenticate(context.Background(), "Bearer "+identify.Token, session.ID)
	if err != nil {
		code, reason := identifyCloseCode(err)
		session.Close(code, reason)
		return
	}
	var selfMember json.RawMessage
	if identify.ResumeToken == "" {
		selfMember = h.loadSelfMember(principal.User.ID)
	}
	var viewable map[string]struct{}
	if h.cfg.ChannelAuthorizer != nil {
		var err error
		viewable, err = h.loadViewableChannels(principal)
		if err != nil {
			h.logger.Warn("channel visibility load failed", "user_id", principal.User.ID, "error", err)
			session.Close(closeInternal, "internal error")
			return
		}
	}
	if !h.attach(session, principal, identify.ResumeToken, selfMember, viewable) {
		return
	}
	session.mediaCapable = hasCapability(identify.Capabilities, mediaCapability)
	_ = conn.SetReadDeadline(time.Time{})

	if h.cfg.Voice != nil {
		h.cfg.Voice.AttachConnection(principal.User.ID, principal.FamilyID, session)
		defer h.cfg.Voice.DisconnectFamily(context.Background(), principal.User.ID, principal.FamilyID)
	}

	heartbeatStarted = true
	go session.heartbeatLoop()
	session.readLoop()
}

func (s *Session) readIdentify() (identifyData, int, string) {
	messageType, raw, err := s.conn.ReadMessage()
	if err != nil {
		if errors.Is(err, websocket.ErrReadLimit) {
			return identifyData{}, websocket.CloseMessageTooBig, "payload too large"
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return identifyData{}, closeIdentifyTimeout, "identify timeout"
		}
		return identifyData{}, 0, ""
	}
	if messageType != websocket.TextMessage {
		return identifyData{}, websocket.CloseUnsupportedData, "text frames only"
	}

	var message inboundMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		return identifyData{}, closeInvalidPayload, "invalid payload"
	}
	if message.Op != opIdentify {
		return identifyData{}, closeInvalidPayload, "IDENTIFY required"
	}
	var data identifyData
	if err := json.Unmarshal(message.D, &data); err != nil {
		return identifyData{}, closeInvalidPayload, "invalid IDENTIFY"
	}
	if len(data.Token) < 16 || len(data.Token) > 4096 {
		return identifyData{}, closeInvalidPayload, "invalid token field"
	}
	if data.GatewayVersion != s.hub.cfg.Version {
		return identifyData{}, closeUnsupportedVersion, "unsupported gateway version"
	}
	return data, 0, ""
}

func (s *Session) readLoop() {
	for {
		messageType, raw, err := s.conn.ReadMessage()
		if err != nil {
			if errors.Is(err, websocket.ErrReadLimit) {
				s.Close(websocket.CloseMessageTooBig, "payload too large")
			}
			return
		}
		if messageType != websocket.TextMessage {
			s.Close(websocket.CloseUnsupportedData, "text frames only")
			return
		}

		var message inboundMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			s.Close(closeInvalidPayload, "invalid payload")
			return
		}

		switch message.Op {
		case opHeartbeat:
			var data heartbeatData
			if err := json.Unmarshal(message.D, &data); err != nil || data.AckSeq == nil {
				s.Close(closeInvalidPayload, "invalid heartbeat")
				return
			}
			ok, limited := s.hub.acceptHeartbeat(s, *data.AckSeq, s.hub.now().UTC())
			if limited {
				s.Close(closeRateLimited, "heartbeat rate limit")
				return
			}
			if !ok {
				return
			}
		case opIdentify:
			s.Close(closeInvalidPayload, "already identified")
			return
		case opVoiceSignal:
			if code, reason := s.handleVoiceSignal(message.D); code != 0 {
				s.Close(code, reason)
				return
			}
		default:
			s.Close(closeInvalidPayload, "unknown opcode")
			return
		}
	}
}

func (s *Session) heartbeatLoop() {
	defer close(s.heartbeatDone)
	ticker := time.NewTicker(s.hub.cfg.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := s.hub.auth.CheckSession(ctx, s.userID, s.familyID)
		cancel()
		if err != nil {
			code, reason := liveCloseCode(err)
			s.Close(code, reason)
			return
		}

		select {
		case <-s.ackNotify:
		default:
		}

		seq := s.hub.CurrentSeq(s.userID)
		if !s.enqueueJSON(heartbeatPayload{
			Op: opHeartbeat,
			D:  heartbeatData{Seq: &seq},
		}) {
			return
		}

		timer := time.NewTimer(s.hub.cfg.HeartbeatTimeout)
		select {
		case <-s.done:
			timer.Stop()
			return
		case <-s.ackNotify:
			timer.Stop()
		case <-timer.C:
			s.Close(closeHeartbeatTimeout, "heartbeat timeout")
			return
		}
	}
}

func (s *Session) writeLoop() {
	defer close(s.writerDone)
	defer func() {
		_ = s.conn.Close()
	}()

	for {
		select {
		case <-s.done:
			s.writeCloseFrame()
			return
		default:
		}

		select {
		case <-s.done:
			s.writeCloseFrame()
			return
		case data := <-s.send:
			_ = s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := s.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				s.Stop()
				return
			}
		}
	}
}

func (s *Session) writeCloseFrame() {
	if s.closeCode == 0 {
		return
	}
	_ = s.conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(s.closeCode, s.closeReason),
		time.Now().Add(closeWriteTimeout),
	)
}

func (s *Session) enqueueJSON(value any) bool {
	raw, err := json.Marshal(value)
	if err != nil {
		s.hub.logger.Error("gateway marshal failed", "session_id", s.ID, "error", err)
		s.Close(closeInternal, "internal error")
		return false
	}
	return s.enqueue(raw)
}

func (s *Session) enqueue(raw []byte) bool {
	select {
	case <-s.done:
		return false
	default:
	}

	select {
	case s.send <- raw:
		return true
	case <-s.done:
		return false
	default:
		s.Close(closeRateLimited, "client is not reading")
		return false
	}
}

// Close requests a close frame with the given code. The first call wins.
func (s *Session) Close(code int, reason string) {
	s.requestClose(code, reason)
}

// Stop closes the connection without sending an application close frame.
func (s *Session) Stop() {
	s.requestClose(0, "")
}

func (s *Session) requestClose(code int, reason string) {
	s.closeOnce.Do(func() {
		s.closeCode = code
		s.closeReason = reason
		close(s.done)
	})
}

func identifyCloseCode(err error) (int, string) {
	switch {
	case auth.IsCode(err, "forbidden"):
		return closeForbidden, "forbidden"
	case auth.IsCode(err, "invalid_signature"),
		auth.IsCode(err, "token_expired"),
		auth.IsCode(err, "token_revoked"),
		auth.IsCode(err, "unauthorized"):
		return closeUnauthorized, "invalid token"
	default:
		return closeUnauthorized, "invalid token"
	}
}

func liveCloseCode(err error) (int, string) {
	switch {
	case auth.IsCode(err, "token_revoked"):
		return closeSessionRevoked, "session revoked"
	case auth.IsCode(err, "forbidden"):
		return closeForbidden, "forbidden"
	default:
		return closeInternal, "internal error"
	}
}
