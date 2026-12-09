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
	"math"
	"time"

	"github.com/huginn/huginn-nest/internal/media"
)

const (
	mediaCapability      = "media.v1"
	voiceFrameCapacity   = 60
	voiceFrameRatePerSec = 30
	voiceSignalTimeout   = 5 * time.Second
)

// Voice bridges gateway connections and the media service. A nil Voice in
// Config keeps the pre-N10 behavior: VOICE_SIGNAL closes with 4000.
type Voice interface {
	// AttachConnection registers the connection as a signal target for the
	// user's refresh-token family. The v1 wire contract cannot name a single
	// gateway connection, so the family is the binding.
	AttachConnection(userID, familyID string, sender media.SignalSender)
	// DisconnectFamily ends the family-bound session and forgets the sender.
	DisconnectFamily(ctx context.Context, userID, familyID string)
	// HandleSignal applies a client signal. Returned sentinels map to close
	// codes; in-band signaling errors are sent by the media service itself.
	HandleSignal(ctx context.Context, userID, familyID string, signal media.Signal) error
}

type voiceSignalPayload struct {
	Op string       `json:"op"`
	D  media.Signal `json:"d"`
}

// SendVoiceSignal implements media.SignalSender. VOICE_SIGNAL is not a
// dispatch: it never consumes a sequence number and never enters the resume
// buffer.
func (s *Session) SendVoiceSignal(signal media.Signal) bool {
	return s.enqueueJSON(voiceSignalPayload{Op: opVoiceSignal, D: signal})
}

// handleVoiceSignal validates and routes one client frame. A non-zero close
// code ends the connection; in-band signaling errors are delivered by media.
func (s *Session) handleVoiceSignal(data json.RawMessage) (int, string) {
	if s.hub.cfg.Voice == nil {
		return closeInvalidPayload, "voice is not available"
	}
	if !s.mediaCapable {
		return closeInvalidPayload, "media.v1 capability required"
	}
	if !s.allowVoiceFrame(s.hub.now()) {
		return closeRateLimited, "voice signaling rate limit"
	}

	var signal media.Signal
	if err := json.Unmarshal(data, &signal); err != nil {
		return closeInvalidPayload, "invalid voice signal"
	}
	if err := media.ValidateSignal(signal); err != nil {
		return closeInvalidPayload, "invalid voice signal"
	}

	ctx, cancel := context.WithTimeout(context.Background(), voiceSignalTimeout)
	defer cancel()
	err := s.hub.cfg.Voice.HandleSignal(ctx, s.userID, s.familyID, signal)
	switch {
	case err == nil:
		return 0, ""
	case errors.Is(err, media.ErrSignalRateAbuse):
		return closeRateLimited, "voice signaling rate limit"
	case errors.Is(err, media.ErrMalformedSignal):
		return closeInvalidPayload, "invalid voice signal"
	default:
		s.hub.logger.Warn("voice signal failed",
			"session_id", s.ID,
			"user_id", s.userID,
			"error", err,
		)
		return closeInvalidPayload, "voice signal rejected"
	}
}

// allowVoiceFrame applies the gateway's outer signaling budget. The media
// service applies its own per-session budget and produces in-band
// rate_limited errors; this outer budget protects the gateway from floods.
func (s *Session) allowVoiceFrame(now time.Time) bool {
	if s.voiceLast.IsZero() {
		s.voiceLast = now
		s.voiceTokens = voiceFrameCapacity
	}
	if elapsed := now.Sub(s.voiceLast).Seconds(); elapsed > 0 {
		s.voiceTokens = math.Min(voiceFrameCapacity, s.voiceTokens+elapsed*voiceFrameRatePerSec)
		s.voiceLast = now
	}
	if s.voiceTokens < 1 {
		return false
	}
	s.voiceTokens--
	return true
}

func hasCapability(capabilities []string, want string) bool {
	for _, capability := range capabilities {
		if capability == want {
			return true
		}
	}
	return false
}
