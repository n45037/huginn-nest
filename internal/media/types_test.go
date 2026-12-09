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

package media

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const testSessionID = "vs_01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestValidateSignalOfferAndAnswer(t *testing.T) {
	for _, signalType := range []SignalType{SignalOffer, SignalAnswer} {
		signal := Signal{
			VoiceSessionID: testSessionID,
			Type:           signalType,
			NegotiationID:  "negotiation-1",
			SDP:            "v=0\r\n",
		}
		if err := ValidateSignal(signal); err != nil {
			t.Errorf("%s: %v", signalType, err)
		}
	}
}

func TestValidateSignalICEAndEndOfCandidates(t *testing.T) {
	mid := "0"
	index := uint16(0)
	ufrag := "ufrag"
	candidate := &Candidate{Candidate: "candidate:1 1 UDP 1 127.0.0.1 5000 typ host", SDPMid: &mid, SDPMLineIndex: &index, UsernameFragment: &ufrag}
	signal := Signal{
		VoiceSessionID: testSessionID,
		Type:           SignalICE,
		NegotiationID:  "negotiation-1",
		Candidate:      &CandidateValue{Value: candidate},
	}
	if err := ValidateSignal(signal); err != nil {
		t.Fatalf("candidate: %v", err)
	}

	end := Signal{
		VoiceSessionID: testSessionID,
		Type:           SignalICE,
		NegotiationID:  "negotiation-1",
		Candidate:      &CandidateValue{},
	}
	if err := ValidateSignal(end); err != nil {
		t.Fatalf("end of candidates: %v", err)
	}
	raw, err := json.Marshal(end)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"candidate":null`) {
		t.Fatalf("end of candidates = %s", raw)
	}
}

func TestValidateSignalRejectsMalformedFrames(t *testing.T) {
	valid := Signal{
		VoiceSessionID: testSessionID,
		Type:           SignalOffer,
		NegotiationID:  "negotiation-1",
		SDP:            "v=0\r\n",
	}
	tests := []struct {
		name   string
		mutate func(*Signal)
	}{
		{name: "short session", mutate: func(s *Signal) { s.VoiceSessionID = "short" }},
		{name: "unknown type", mutate: func(s *Signal) { s.Type = "renegotiate" }},
		{name: "client error", mutate: func(s *Signal) {
			s.Type = SignalError
			s.Code = "invalid_sdp"
			s.Message = "no"
			fatal := false
			s.Fatal = &fatal
		}},
		{name: "short negotiation", mutate: func(s *Signal) { s.NegotiationID = "n" }},
		{name: "empty sdp", mutate: func(s *Signal) { s.SDP = "" }},
		{name: "candidate without value", mutate: func(s *Signal) {
			s.Type = SignalICE
			s.Candidate = nil
		}},
		{name: "empty candidate", mutate: func(s *Signal) {
			s.Type = SignalICE
			s.Candidate = &CandidateValue{Value: &Candidate{}}
		}},
		{name: "oversized candidate", mutate: func(s *Signal) {
			s.Type = SignalICE
			s.Candidate = &CandidateValue{Value: &Candidate{Candidate: strings.Repeat("a", 2049)}}
		}},
		{name: "offer with code", mutate: func(s *Signal) { s.Code = "invalid_sdp" }},
		{name: "offer with candidate", mutate: func(s *Signal) { s.Candidate = &CandidateValue{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signal := valid
			tt.mutate(&signal)
			if err := ValidateSignal(signal); !errors.Is(err, ErrMalformedSignal) {
				t.Fatalf("error = %v, want ErrMalformedSignal", err)
			}
		})
	}
}

func TestSignalErrorSelfMarshals(t *testing.T) {
	fatal := true
	signal := Signal{
		VoiceSessionID: testSessionID,
		Type:           SignalError,
		Code:           SignalCodeInvalidSDP,
		Message:        "The SDP offer could not be applied.",
		Fatal:          &fatal,
	}
	raw, err := json.Marshal(signal)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded["type"] != "error" || decoded["code"] != SignalCodeInvalidSDP || decoded["fatal"] != true {
		t.Fatalf("signal = %s", raw)
	}
	if _, ok := decoded["candidate"]; ok {
		t.Fatalf("error signal contains candidate: %s", raw)
	}
}

func TestSignalCandidatePresence(t *testing.T) {
	endJSON := `{"voice_session_id":"` + testSessionID + `","type":"ice","negotiation_id":"negotiation-1","candidate":null}`
	var end Signal
	if err := json.Unmarshal([]byte(endJSON), &end); err != nil {
		t.Fatalf("unmarshal end of candidates: %v", err)
	}
	if err := ValidateSignal(end); err != nil {
		t.Fatalf("explicit null candidate: %v", err)
	}

	absentJSON := `{"voice_session_id":"` + testSessionID + `","type":"ice","negotiation_id":"negotiation-1"}`
	var absent Signal
	if err := json.Unmarshal([]byte(absentJSON), &absent); err != nil {
		t.Fatalf("unmarshal absent candidate: %v", err)
	}
	if err := ValidateSignal(absent); !errors.Is(err, ErrMalformedSignal) {
		t.Fatalf("absent candidate error = %v", err)
	}

	offerJSON := `{"voice_session_id":"` + testSessionID + `","type":"offer","negotiation_id":"negotiation-1","sdp":"v=0\r\n","candidate":null}`
	var offer Signal
	if err := json.Unmarshal([]byte(offerJSON), &offer); err != nil {
		t.Fatalf("unmarshal offer: %v", err)
	}
	if err := ValidateSignal(offer); !errors.Is(err, ErrMalformedSignal) {
		t.Fatalf("offer with candidate error = %v", err)
	}
}

func TestValidateChannelStateShape(t *testing.T) {
	channelID := testVoice1
	state := VoiceState{
		ChannelID:      &channelID,
		UserID:         testUserA,
		VoiceSessionID: testSessionID,
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, field := range []string{
		`"channel_id"`, `"user_id"`, `"self_mute"`, `"self_deaf"`,
		`"server_mute"`, `"server_deaf"`, `"voice_session_id"`,
		`"self_video"`, `"self_stream"`,
	} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("state missing %s: %s", field, raw)
		}
	}

	state.ChannelID = nil
	state.VoiceSessionID = ""
	raw, err = json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal null: %v", err)
	}
	if !strings.Contains(string(raw), `"channel_id":null`) {
		t.Errorf("null channel = %s", raw)
	}
	if strings.Contains(string(raw), "voice_session_id") {
		t.Errorf("left state contains a session ID: %s", raw)
	}
}
