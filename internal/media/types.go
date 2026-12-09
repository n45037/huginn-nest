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

// Package media implements voice state, the pinned voice REST surface, the
// embedded Pion SFU, and VOICE_SIGNAL handling. The wire shapes follow
// spec/schemas/nest/voice-*.yaml and spec/schemas/gateway/voice-signal.yaml.
package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// Gateway events emitted by the media subsystem.
const (
	EventVoiceState    = "voice.state"
	EventVoiceSpeaking = "voice.speaking"
)

// SignalType is the VOICE_SIGNAL payload type.
type SignalType string

// Known VOICE_SIGNAL types.
const (
	SignalOffer  SignalType = "offer"
	SignalAnswer SignalType = "answer"
	SignalICE    SignalType = "ice"
	SignalError  SignalType = "error"
)

// VoiceState is the shared roster record used by REST and voice.state.
type VoiceState struct {
	ChannelID      *string `json:"channel_id"`
	UserID         string  `json:"user_id"`
	SelfMute       bool    `json:"self_mute"`
	SelfDeaf       bool    `json:"self_deaf"`
	ServerMute     bool    `json:"server_mute"`
	ServerDeaf     bool    `json:"server_deaf"`
	VoiceSessionID string  `json:"voice_session_id,omitempty"`
	SelfVideo      bool    `json:"self_video"`
	SelfStream     bool    `json:"self_stream"`
}

// OpusPolicy is the Opus encoding policy advertised to clients.
type OpusPolicy struct {
	SampleRateHz    int  `json:"sample_rate_hz"`
	Channels        int  `json:"channels"`
	FrameDurationMS int  `json:"frame_duration_ms"`
	MaxBitrateBPS   int  `json:"max_bitrate_bps"`
	DTX             bool `json:"dtx"`
	FEC             bool `json:"fec"`
}

// MediaPolicy is the codec and capacity policy advertised in VoiceSession.
type MediaPolicy struct {
	AudioCodecs     []string   `json:"audio_codecs"`
	VideoCodecs     []string   `json:"video_codecs"`
	Opus            OpusPolicy `json:"opus"`
	MaxParticipants int        `json:"max_participants"`
}

// ICEServer is one RTCIceServer-shaped entry. Credentials are generated per
// session and never logged or placed in events.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// Session is the response to a successful join or self update.
type Session struct {
	VoiceSessionID string       `json:"voice_session_id"`
	ChannelID      string       `json:"channel_id"`
	UserID         string       `json:"user_id"`
	SelfMute       bool         `json:"self_mute"`
	SelfDeaf       bool         `json:"self_deaf"`
	SelfVideo      bool         `json:"self_video"`
	SelfStream     bool         `json:"self_stream"`
	ServerMute     bool         `json:"server_mute"`
	ServerDeaf     bool         `json:"server_deaf"`
	Polite         bool         `json:"polite"`
	ICEServers     []ICEServer  `json:"ice_servers"`
	Media          MediaPolicy  `json:"media"`
	Participants   []VoiceState `json:"participants"`
}

// Roster is the GET /voice response.
type Roster struct {
	ChannelID    string       `json:"channel_id"`
	Participants []VoiceState `json:"participants"`
}

// JoinRequest is the optional POST /voice body.
type JoinRequest struct {
	SelfMute   bool `json:"self_mute"`
	SelfDeaf   bool `json:"self_deaf"`
	SelfVideo  bool `json:"self_video"`
	SelfStream bool `json:"self_stream"`
}

// UpdateRequest is the PATCH /voice body. Nil fields are unchanged.
type UpdateRequest struct {
	SelfMute   *bool `json:"self_mute"`
	SelfDeaf   *bool `json:"self_deaf"`
	SelfVideo  *bool `json:"self_video"`
	SelfStream *bool `json:"self_stream"`
}

// Empty reports whether no field was supplied.
func (r UpdateRequest) Empty() bool {
	return r.SelfMute == nil && r.SelfDeaf == nil && r.SelfVideo == nil && r.SelfStream == nil
}

// ModerationRequest is the PATCH /voice/{user_id} body.
type ModerationRequest struct {
	ServerMute *bool `json:"server_mute"`
	ServerDeaf *bool `json:"server_deaf"`
}

// Empty reports whether no field was supplied.
func (r ModerationRequest) Empty() bool {
	return r.ServerMute == nil && r.ServerDeaf == nil
}

// Candidate is the ICE candidate object carried by a VOICE_SIGNAL.
type Candidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdp_mid"`
	SDPMLineIndex    *uint16 `json:"sdp_mline_index"`
	UsernameFragment *string `json:"username_fragment"`
}

// CandidateValue distinguishes an absent candidate field from an explicit
// JSON null (end-of-candidates).
type CandidateValue struct {
	Value *Candidate
}

// MarshalJSON renders the value or an explicit null.
func (v CandidateValue) MarshalJSON() ([]byte, error) {
	if v.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.Value)
}

// UnmarshalJSON accepts an object or null.
func (v *CandidateValue) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		v.Value = nil
		return nil
	}
	var candidate Candidate
	if err := json.Unmarshal(data, &candidate); err != nil {
		return err
	}
	v.Value = &candidate
	return nil
}

// Signal is the VOICE_SIGNAL d object.
type Signal struct {
	VoiceSessionID string          `json:"voice_session_id"`
	Type           SignalType      `json:"type"`
	NegotiationID  string          `json:"negotiation_id,omitempty"`
	SDP            string          `json:"sdp,omitempty"`
	Candidate      *CandidateValue `json:"candidate,omitempty"`
	Code           string          `json:"code,omitempty"`
	Message        string          `json:"message,omitempty"`
	Fatal          *bool           `json:"fatal,omitempty"`

	// candidateSet records that the JSON frame carried a candidate property,
	// including an explicit null. Pointer decoding alone cannot distinguish
	// "absent" from null.
	candidateSet bool
}

// UnmarshalJSON distinguishes an absent candidate field from an explicit null.
func (s *Signal) UnmarshalJSON(data []byte) error {
	type signalAlias Signal
	var decoded struct {
		*signalAlias
		Candidate json.RawMessage `json:"candidate"`
	}
	decoded.signalAlias = (*signalAlias)(s)
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if len(decoded.Candidate) == 0 {
		s.candidateSet = false
		s.Candidate = nil
		return nil
	}
	s.candidateSet = true
	if string(decoded.Candidate) == "null" {
		s.Candidate = nil
		return nil
	}
	var candidate Candidate
	if err := json.Unmarshal(decoded.Candidate, &candidate); err != nil {
		return err
	}
	s.Candidate = &CandidateValue{Value: &candidate}
	return nil
}

// Speaking is the voice.speaking dispatch payload. It is advisory; the roster
// record is VoiceState.
type Speaking struct {
	ChannelID string `json:"channel_id"`
	UserID    string `json:"user_id"`
	Speaking  bool   `json:"speaking"`
}

// SignalError codes from spec/docs/errors.md section 6.
const (
	SignalCodeInvalidSDP          = "invalid_sdp"
	SignalCodeInvalidCandidate    = "invalid_candidate"
	SignalCodeUnknownSession      = "unknown_session"
	SignalCodeSessionExpired      = "session_expired"
	SignalCodeNegotiationConflict = "negotiation_conflict"
	SignalCodeUnsupportedMedia    = "unsupported_media"
	SignalCodeRateLimited         = "rate_limited"
	SignalCodeInternal            = "internal"
)

// ErrMalformedSignal means a VOICE_SIGNAL frame violates the pinned schema and
// the gateway must close with 4000.
var ErrMalformedSignal = errors.New("media: malformed VOICE_SIGNAL")

// ErrSignalRateAbuse means a client sustained signaling abuse and the gateway
// must close with 4009.
var ErrSignalRateAbuse = errors.New("media: sustained VOICE_SIGNAL abuse")

// ErrVoiceDisabled means voice signaling is not enabled on this nest.
var ErrVoiceDisabled = errors.New("media: voice is disabled")

// ErrSignalSessionGone means the session ended between validation and
// delivery. The caller sends a fatal session_expired error.
var ErrSignalSessionGone = errors.New("media: voice session ended")

var (
	userIDPattern      = regexp.MustCompile(`^usr_[0-9A-HJKMNP-TV-Z]{26}$`)
	sessionIDPattern   = regexp.MustCompile(`^[A-Za-z0-9._~-]{16,128}$`)
	negotiationPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{8,64}$`)
	codePattern        = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// ValidateSignal checks a client-to-server VOICE_SIGNAL against the pinned
// schema rules. It never accepts type=error from a client.
func ValidateSignal(signal Signal) error {
	if !sessionIDPattern.MatchString(signal.VoiceSessionID) {
		return fmt.Errorf("%w: invalid voice_session_id", ErrMalformedSignal)
	}
	switch signal.Type {
	case SignalOffer, SignalAnswer:
		if !negotiationPattern.MatchString(signal.NegotiationID) {
			return fmt.Errorf("%w: invalid negotiation_id", ErrMalformedSignal)
		}
		if len(signal.SDP) < 1 || len(signal.SDP) > 262144 {
			return fmt.Errorf("%w: invalid sdp size", ErrMalformedSignal)
		}
		if signal.Candidate != nil || signal.candidateSet || signal.Code != "" || signal.Message != "" || signal.Fatal != nil {
			return fmt.Errorf("%w: offer and answer carry only sdp", ErrMalformedSignal)
		}
	case SignalICE:
		if !negotiationPattern.MatchString(signal.NegotiationID) {
			return fmt.Errorf("%w: invalid negotiation_id", ErrMalformedSignal)
		}
		if signal.Candidate == nil && !signal.candidateSet {
			return fmt.Errorf("%w: ice requires candidate", ErrMalformedSignal)
		}
		if signal.SDP != "" || signal.Code != "" || signal.Message != "" || signal.Fatal != nil {
			return fmt.Errorf("%w: ice carries only candidate", ErrMalformedSignal)
		}
		if signal.Candidate != nil {
			if candidate := signal.Candidate.Value; candidate != nil {
				if len(candidate.Candidate) < 1 || len(candidate.Candidate) > 2048 {
					return fmt.Errorf("%w: invalid candidate size", ErrMalformedSignal)
				}
				if candidate.SDPMid != nil && len(*candidate.SDPMid) > 64 {
					return fmt.Errorf("%w: invalid sdp_mid size", ErrMalformedSignal)
				}
				if candidate.UsernameFragment != nil && len(*candidate.UsernameFragment) > 256 {
					return fmt.Errorf("%w: invalid username_fragment size", ErrMalformedSignal)
				}
			}
		}
	case SignalError:
		return fmt.Errorf("%w: clients must not send error", ErrMalformedSignal)
	default:
		return fmt.Errorf("%w: unknown signal type", ErrMalformedSignal)
	}
	return nil
}

// ValidSignalCode reports whether code is a pinned signaling error code.
func ValidSignalCode(code string) bool {
	switch code {
	case SignalCodeInvalidSDP, SignalCodeInvalidCandidate, SignalCodeUnknownSession,
		SignalCodeSessionExpired, SignalCodeNegotiationConflict, SignalCodeUnsupportedMedia,
		SignalCodeRateLimited, SignalCodeInternal:
		return true
	default:
		return codePattern.MatchString(code)
	}
}
