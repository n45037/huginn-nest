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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fasthttp/websocket"

	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/media"
)

const (
	voiceTestSession = "vs_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	voiceTestNeg     = "negotiation-0001"
	voiceTestSDP     = "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\n"
)

type voiceAttachment struct {
	userID   string
	familyID string
}

type fakeVoice struct {
	mu         sync.Mutex
	attached   []voiceAttachment
	detached   []voiceAttachment
	signals    []media.Signal
	sender     media.SignalSender
	onSignal   func(sender media.SignalSender, signal media.Signal)
	handleErr  error
	handleCall int
}

func (f *fakeVoice) AttachConnection(userID, familyID string, sender media.SignalSender) {
	f.mu.Lock()
	f.attached = append(f.attached, voiceAttachment{userID: userID, familyID: familyID})
	f.sender = sender
	f.mu.Unlock()
}

func (f *fakeVoice) DisconnectFamily(_ context.Context, userID, familyID string) {
	f.mu.Lock()
	f.detached = append(f.detached, voiceAttachment{userID: userID, familyID: familyID})
	f.mu.Unlock()
}

func (f *fakeVoice) HandleSignal(_ context.Context, _ string, _ string, signal media.Signal) error {
	f.mu.Lock()
	f.signals = append(f.signals, signal)
	f.handleCall++
	handler := f.onSignal
	sender := f.sender
	err := f.handleErr
	f.mu.Unlock()
	if handler != nil {
		handler(sender, signal)
	}
	return err
}

func (f *fakeVoice) attachCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.attached)
}

func (f *fakeVoice) detachCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.detached)
}

func (f *fakeVoice) signalCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.signals)
}

func sendIdentifyWithCapabilities(t *testing.T, conn *websocket.Conn, token, version string, capabilities []string) {
	t.Helper()
	data := map[string]any{
		"token":           token,
		"gateway_version": version,
		"capabilities":    capabilities,
	}
	raw, err := json.Marshal(map[string]any{"op": opIdentify, "d": data})
	if err != nil {
		t.Fatalf("marshal identify: %v", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write identify: %v", err)
	}
}

func sendRawVoiceSignal(t *testing.T, conn *websocket.Conn, data any) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"op": opVoiceSignal, "d": data})
	if err != nil {
		t.Fatalf("marshal voice signal: %v", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write voice signal: %v", err)
	}
}

func sendClientOffer(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	sendRawVoiceSignal(t, conn, map[string]any{
		"voice_session_id": voiceTestSession,
		"type":             "offer",
		"negotiation_id":   voiceTestNeg,
		"sdp":              voiceTestSDP,
	})
}

func readVoiceSignal(t *testing.T, conn *websocket.Conn) media.Signal {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		message := readMessage(t, conn)
		switch message.Op {
		case opHeartbeat, opDispatch:
			continue
		case opVoiceSignal:
			var signal media.Signal
			if err := json.Unmarshal(message.D, &signal); err != nil {
				t.Fatalf("decode voice signal: %v", err)
			}
			return signal
		default:
			t.Fatalf("unexpected op = %q", message.Op)
		}
	}
	t.Fatal("timed out waiting for VOICE_SIGNAL")
	return media.Signal{}
}

func waitForVoice(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestVoiceSignalWithoutServiceCloses(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), nil)
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{mediaCapability})
	_ = readReady(t, conn)

	sendClientOffer(t, conn)
	if got := readCloseCode(t, conn); got != closeInvalidPayload {
		t.Fatalf("close code = %d, want %d", got, closeInvalidPayload)
	}
}

func TestVoiceSignalRequiresMediaCapability(t *testing.T) {
	voice := &fakeVoice{}
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = voice })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", nil)
	_ = readReady(t, conn)

	sendClientOffer(t, conn)
	if got := readCloseCode(t, conn); got != closeInvalidPayload {
		t.Fatalf("close code = %d, want %d", got, closeInvalidPayload)
	}
	if voice.signalCount() != 0 {
		t.Fatalf("voice handled %d signals without the capability", voice.signalCount())
	}
}

func TestVoiceSignalAttachDetachAndRoundTrip(t *testing.T) {
	voice := &fakeVoice{}
	voice.onSignal = func(sender media.SignalSender, signal media.Signal) {
		if sender == nil {
			return
		}
		sender.SendVoiceSignal(media.Signal{
			VoiceSessionID: signal.VoiceSessionID,
			Type:           media.SignalAnswer,
			NegotiationID:  signal.NegotiationID,
			SDP:            voiceTestSDP,
		})
		sender.SendVoiceSignal(media.Signal{
			VoiceSessionID: signal.VoiceSessionID,
			Type:           media.SignalICE,
			NegotiationID:  signal.NegotiationID,
			Candidate: &media.CandidateValue{Value: &media.Candidate{
				Candidate: "candidate:1 1 UDP 1 127.0.0.1 5000 typ host",
			}},
		})
	}
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = voice })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{"other.v1", mediaCapability})
	_ = readReady(t, conn)

	waitForVoice(t, "attach", func() bool { return voice.attachCount() == 1 })
	voice.mu.Lock()
	attachment := voice.attached[0]
	voice.mu.Unlock()
	if attachment.userID != userA.User.ID || attachment.familyID != userA.FamilyID {
		t.Fatalf("attachment = %+v", attachment)
	}

	sendClientOffer(t, conn)
	answer := readVoiceSignal(t, conn)
	if answer.Type != media.SignalAnswer || answer.NegotiationID != voiceTestNeg || answer.SDP != voiceTestSDP {
		t.Fatalf("answer = %+v", answer)
	}
	candidate := readVoiceSignal(t, conn)
	if candidate.Type != media.SignalICE || candidate.Candidate == nil || candidate.Candidate.Value == nil {
		t.Fatalf("candidate = %+v", candidate)
	}
	if !strings.HasPrefix(candidate.Candidate.Value.Candidate, "candidate:") {
		t.Fatalf("candidate value = %q", candidate.Candidate.Value.Candidate)
	}

	if voice.signalCount() != 1 {
		t.Fatalf("signals = %d, want 1", voice.signalCount())
	}

	_ = conn.Close()
	waitForVoice(t, "detach", func() bool { return voice.detachCount() == 1 })
	voice.mu.Lock()
	detached := voice.detached[0]
	voice.mu.Unlock()
	if detached.userID != userA.User.ID || detached.familyID != userA.FamilyID {
		t.Fatalf("detached = %+v", detached)
	}
}

func TestVoiceSignalMalformedFrameCloses(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = &fakeVoice{} })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{mediaCapability})
	_ = readReady(t, conn)

	sendRawVoiceSignal(t, conn, map[string]any{
		"voice_session_id": voiceTestSession,
		"type":             "offer",
	})
	if got := readCloseCode(t, conn); got != closeInvalidPayload {
		t.Fatalf("close code = %d, want %d", got, closeInvalidPayload)
	}
}

func TestVoiceSignalClientErrorCloses(t *testing.T) {
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = &fakeVoice{} })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{mediaCapability})
	_ = readReady(t, conn)

	fatal := true
	sendRawVoiceSignal(t, conn, map[string]any{
		"voice_session_id": voiceTestSession,
		"type":             "error",
		"code":             "invalid_sdp",
		"message":          "nope",
		"fatal":            fatal,
	})
	if got := readCloseCode(t, conn); got != closeInvalidPayload {
		t.Fatalf("close code = %d, want %d", got, closeInvalidPayload)
	}
}

func TestVoiceSignalAbuseCloses(t *testing.T) {
	voice := &fakeVoice{handleErr: media.ErrSignalRateAbuse}
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = voice })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{mediaCapability})
	_ = readReady(t, conn)

	sendClientOffer(t, conn)
	if got := readCloseCode(t, conn); got != closeRateLimited {
		t.Fatalf("close code = %d, want %d", got, closeRateLimited)
	}
}

func TestVoiceSignalOuterBudgetCloses(t *testing.T) {
	voice := &fakeVoice{}
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = voice })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{mediaCapability})
	_ = readReady(t, conn)

	for i := 0; i < voiceFrameCapacity+5; i++ {
		raw, err := json.Marshal(map[string]any{"op": opVoiceSignal, "d": map[string]any{
			"voice_session_id": voiceTestSession,
			"type":             "offer",
			"negotiation_id":   voiceTestNeg,
			"sdp":              voiceTestSDP,
		}})
		if err != nil {
			t.Fatalf("marshal voice signal: %v", err)
		}
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			// The gateway may close mid-flood; the close frame is still read.
			break
		}
	}
	if got := readCloseCode(t, conn); got != closeRateLimited {
		t.Fatalf("close code = %d, want %d", got, closeRateLimited)
	}
}

func TestVoiceSignalDoesNotConsumeSequence(t *testing.T) {
	voice := &fakeVoice{}
	env := newGatewayTestEnv(t, newFakeAuthenticator(map[string]auth.Principal{
		"test-token-1234567890": userA,
	}), func(cfg *Config) { cfg.Voice = voice })
	conn := env.dial(t)
	readHello(t, conn)
	sendIdentifyWithCapabilities(t, conn, "test-token-1234567890", "1", []string{mediaCapability})
	_ = readReady(t, conn)

	before := env.hub.CurrentSeq(userA.User.ID)
	sendClientOffer(t, conn)
	waitForVoice(t, "signal", func() bool { return voice.signalCount() == 1 })
	time.Sleep(100 * time.Millisecond)
	after := env.hub.CurrentSeq(userA.User.ID)
	if before != after {
		t.Fatalf("sequence moved %d -> %d", before, after)
	}
}
