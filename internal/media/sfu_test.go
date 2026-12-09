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
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

const sfuTestTimeout = 20 * time.Second

type signalSink struct {
	ch chan Signal
}

func newSignalSink() *signalSink {
	return &signalSink{ch: make(chan Signal, 256)}
}

func (s *signalSink) SendVoiceSignal(signal Signal) bool {
	select {
	case s.ch <- signal:
		return true
	default:
		return false
	}
}

func (s *signalSink) next(t *testing.T, timeout time.Duration) Signal {
	t.Helper()
	select {
	case signal := <-s.ch:
		return signal
	case <-time.After(timeout):
		t.Fatal("timed out waiting for a voice signal")
		return Signal{}
	}
}

type headlessPeer struct {
	t       *testing.T
	service *Service
	userID  string
	family  string
	channel string

	pc      *webrtc.PeerConnection
	mic     *webrtc.TrackLocalStaticRTP
	sink    *signalSink
	errors  chan Signal
	gotRTP  chan *rtp.Packet
	answers chan string

	mu         sync.Mutex
	remoteSet  bool
	offerID    string
	localNeg   string
	pendingICE []webrtc.ICECandidateInit
	offerSDP   string
	seq        uint32
	ts         uint32

	connected chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func newSFUTestEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := DefaultConfig()
	cfg.includeLoopback = true
	return newTestEnv(t, cfg)
}

func newHeadlessPeer(t *testing.T, env *testEnv, userID, family, channelID string) *headlessPeer {
	t.Helper()
	ctx := context.Background()
	session, _, err := env.service.Join(ctx, userID, false, family, channelID, JoinRequest{})
	if err != nil {
		t.Fatalf("join %s: %v", userID, err)
	}
	p := &headlessPeer{
		t:         t,
		service:   env.service,
		userID:    userID,
		family:    family,
		channel:   channelID,
		sink:      newSignalSink(),
		errors:    make(chan Signal, 64),
		gotRTP:    make(chan *rtp.Packet, 256),
		answers:   make(chan string, 8),
		connected: make(chan struct{}, 4),
		closed:    make(chan struct{}),
	}
	env.service.AttachConnection(userID, family, p.sink)

	setting := webrtc.SettingEngine{}
	setting.SetIncludeLoopbackCandidate(true)
	setting.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	api := webrtc.NewAPI(webrtc.WithSettingEngine(setting))
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("client peer connection: %v", err)
	}
	p.pc = pc
	mic, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeOpus,
		ClockRate:   48000,
		Channels:    2,
		SDPFmtpLine: "minptime=10;useinbandfec=1",
	}, "mic-"+session.VoiceSessionID, "voice")
	if err != nil {
		t.Fatalf("client mic track: %v", err)
	}
	p.mic = mic
	if _, err := pc.AddTrack(mic); err != nil {
		t.Fatalf("client add track: %v", err)
	}

	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		p.mu.Lock()
		neg := p.localNeg
		p.mu.Unlock()
		if neg == "" {
			return
		}
		if candidate == nil {
			p.sink.ch <- Signal{VoiceSessionID: session.VoiceSessionID, Type: SignalICE, NegotiationID: neg, Candidate: &CandidateValue{}}
			return
		}
		init := candidate.ToJSON()
		p.sink.ch <- Signal{
			VoiceSessionID: session.VoiceSessionID,
			Type:           SignalICE,
			NegotiationID:  neg,
			Candidate: &CandidateValue{Value: &Candidate{
				Candidate:     init.Candidate,
				SDPMid:        init.SDPMid,
				SDPMLineIndex: init.SDPMLineIndex,
			}},
		}
	})
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		go p.readTrack(track)
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected {
			select {
			case p.connected <- struct{}{}:
			default:
			}
		}
	})

	go p.loop(session.VoiceSessionID)
	t.Cleanup(func() {
		p.closeOnce.Do(func() { close(p.closed) })
		_ = pc.Close()
		_, _ = env.service.Leave(context.Background(), userID, false, channelID)
	})
	p.offer(false)
	return p
}

func (p *headlessPeer) loop(sessionID string) {
	for {
		select {
		case <-p.closed:
			return
		case signal := <-p.sink.ch:
			p.handleSignal(sessionID, signal)
		}
	}
}

func (p *headlessPeer) handleSignal(sessionID string, signal Signal) {
	switch signal.Type {
	case SignalAnswer:
		p.mu.Lock()
		if p.offerID != signal.NegotiationID {
			p.mu.Unlock()
			return
		}
		p.offerID = ""
		p.mu.Unlock()
		if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: signal.SDP}); err != nil {
			p.t.Logf("client apply answer: %v", err)
			return
		}
		p.markRemoteSet()
		select {
		case p.answers <- signal.NegotiationID:
		default:
		}
	case SignalOffer:
		p.mu.Lock()
		p.localNeg = signal.NegotiationID
		p.offerID = ""
		p.mu.Unlock()
		if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: signal.SDP}); err != nil {
			p.t.Logf("client apply offer: %v", err)
			return
		}
		answer, err := p.pc.CreateAnswer(nil)
		if err != nil {
			p.t.Logf("client create answer: %v", err)
			return
		}
		if err := p.pc.SetLocalDescription(answer); err != nil {
			p.t.Logf("client set local answer: %v", err)
			return
		}
		p.markRemoteSet()
		p.send(Signal{
			VoiceSessionID: sessionID,
			Type:           SignalAnswer,
			NegotiationID:  signal.NegotiationID,
			SDP:            answer.SDP,
		})
	case SignalICE:
		if signal.Candidate == nil || signal.Candidate.Value == nil {
			p.addCandidate(webrtc.ICECandidateInit{})
			return
		}
		value := signal.Candidate.Value
		p.addCandidate(webrtc.ICECandidateInit{
			Candidate:        value.Candidate,
			SDPMid:           value.SDPMid,
			SDPMLineIndex:    value.SDPMLineIndex,
			UsernameFragment: value.UsernameFragment,
		})
	case SignalError:
		select {
		case p.errors <- signal:
		default:
		}
	}
}

func (p *headlessPeer) addCandidate(candidate webrtc.ICECandidateInit) {
	p.mu.Lock()
	if !p.remoteSet {
		p.pendingICE = append(p.pendingICE, candidate)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	_ = p.pc.AddICECandidate(candidate)
}

func (p *headlessPeer) markRemoteSet() {
	p.mu.Lock()
	p.remoteSet = true
	pending := p.pendingICE
	p.pendingICE = nil
	p.mu.Unlock()
	for _, candidate := range pending {
		_ = p.pc.AddICECandidate(candidate)
	}
}

func (p *headlessPeer) readTrack(track *webrtc.TrackRemote) {
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		select {
		case p.gotRTP <- packet:
		default:
		}
	}
}

func (p *headlessPeer) send(signal Signal) {
	if err := p.service.HandleSignal(context.Background(), p.userID, p.family, signal); err != nil {
		p.t.Logf("client signal %s: %v", signal.Type, err)
	}
}

func (p *headlessPeer) offer(iceRestart bool) {
	p.mu.Lock()
	p.localNeg = fmt.Sprintf("negotiation-%s-%d", p.userID, time.Now().UnixNano())
	neg := p.localNeg
	p.mu.Unlock()

	offerOptions := &webrtc.OfferOptions{ICERestart: iceRestart}
	offer, err := p.pc.CreateOffer(offerOptions)
	if err != nil {
		p.t.Logf("client create offer: %v", err)
		return
	}
	p.mu.Lock()
	p.offerID = neg
	p.offerSDP = offer.SDP
	p.mu.Unlock()
	if err := p.pc.SetLocalDescription(offer); err != nil {
		p.t.Logf("client set local offer: %v", err)
		return
	}
	p.send(Signal{
		VoiceSessionID: p.currentSessionID(),
		Type:           SignalOffer,
		NegotiationID:  neg,
		SDP:            offer.SDP,
	})
}

func (p *headlessPeer) currentSessionID() string {
	p.service.mu.RLock()
	defer p.service.mu.RUnlock()
	session := p.service.sessions[p.userID]
	if session == nil {
		return ""
	}
	return session.id
}

func (p *headlessPeer) waitConnected(t *testing.T) {
	t.Helper()
	deadline := time.NewTimer(sfuTestTimeout)
	defer deadline.Stop()
	for {
		select {
		case <-p.connected:
			if p.pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
				return
			}
		case <-deadline.C:
			t.Fatalf("%s did not connect (state %s)", p.userID, p.pc.ConnectionState())
		}
	}
}

func (p *headlessPeer) writeAudio(packets int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := 0; i < packets; i++ {
		p.seq++
		p.ts += 960
		_ = p.mic.WriteRTP(&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				PayloadType:    111,
				SequenceNumber: uint16(p.seq),
				Timestamp:      p.ts,
				SSRC:           0x1234,
			},
			Payload: []byte{0xf8, 0xff, 0xfe},
		})
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *headlessPeer) drainRTP() {
	for {
		select {
		case <-p.gotRTP:
		default:
			return
		}
	}
}

func waitForRTP(t *testing.T, sender, receiver *headlessPeer) {
	t.Helper()
	receiver.drainRTP()
	deadline := time.Now().Add(sfuTestTimeout)
	for time.Now().Before(deadline) {
		sender.writeAudio(6)
		select {
		case <-receiver.gotRTP:
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("%s did not receive RTP from %s", receiver.userID, sender.userID)
}

func assertNoRTP(t *testing.T, sender, receiver *headlessPeer) {
	t.Helper()
	receiver.drainRTP()
	sender.writeAudio(10)
	select {
	case <-receiver.gotRTP:
		t.Fatalf("%s received RTP from %s while forwarding was disabled", receiver.userID, sender.userID)
	case <-time.After(700 * time.Millisecond):
	}
}

func (p *headlessPeer) waitError(t *testing.T, code string) Signal {
	t.Helper()
	deadline := time.NewTimer(sfuTestTimeout)
	defer deadline.Stop()
	for {
		select {
		case signal := <-p.errors:
			if signal.Code == code {
				return signal
			}
		case <-deadline.C:
			t.Fatalf("%s did not receive a %s error", p.userID, code)
			return Signal{}
		}
	}
}

func assertNoError(t *testing.T, p *headlessPeer) {
	t.Helper()
	select {
	case signal := <-p.errors:
		t.Fatalf("%s received unexpected error %s", p.userID, signal.Code)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestSFUOfferAnswerAndAudioForwarding(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)

	waitForRTP(t, alice, bob)
	waitForRTP(t, bob, alice)
}

func TestSFUMultiPeerFanOut(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	carol := newHeadlessPeer(t, env, testUserC, testFamily1, testVoice1)
	carol.waitConnected(t)

	waitForRTP(t, alice, bob)
	waitForRTP(t, alice, carol)
}

func TestSFUServerMuteAndDeafen(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForRTP(t, alice, bob)

	muted := true
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserA, ModerationRequest{ServerMute: &muted}); err != nil {
		t.Fatalf("server mute: %v", err)
	}
	assertNoRTP(t, alice, bob)

	muted = false
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserA, ModerationRequest{ServerMute: &muted}); err != nil {
		t.Fatalf("server unmute: %v", err)
	}
	waitForRTP(t, alice, bob)

	deafened := true
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserB, ModerationRequest{ServerDeaf: &deafened}); err != nil {
		t.Fatalf("server deafen: %v", err)
	}
	assertNoRTP(t, alice, bob)

	deafened = false
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserB, ModerationRequest{ServerDeaf: &deafened}); err != nil {
		t.Fatalf("server undeafen: %v", err)
	}
	waitForRTP(t, alice, bob)

	selfDeaf := true
	if _, err := env.service.Update(ctx, testUserB, false, testVoice1, UpdateRequest{SelfDeaf: &selfDeaf}); err != nil {
		t.Fatalf("self deafen: %v", err)
	}
	assertNoRTP(t, alice, bob)
	selfDeaf = false
	if _, err := env.service.Update(ctx, testUserB, false, testVoice1, UpdateRequest{SelfDeaf: &selfDeaf}); err != nil {
		t.Fatalf("self undeafen: %v", err)
	}
	waitForRTP(t, alice, bob)
}

func TestSFUICERestart(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForRTP(t, alice, bob)
	waitForRTP(t, bob, alice)

	alice.offer(true)
	alice.waitConnected(t)
	waitForRTP(t, alice, bob)
	waitForRTP(t, bob, alice)
}

func TestSFUInvalidSDPAndCandidate(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)

	sessionID := alice.currentSessionID()
	if err := env.service.HandleSignal(context.Background(), testUserA, testFamily1, Signal{
		VoiceSessionID: sessionID,
		Type:           SignalOffer,
		NegotiationID:  "negotiation-bad-sdp",
		SDP:            "this is not sdp",
	}); err != nil {
		t.Fatalf("invalid sdp: %v", err)
	}
	signal := alice.waitError(t, SignalCodeInvalidSDP)
	if signal.Fatal == nil || *signal.Fatal {
		t.Errorf("invalid_sdp fatal = %v", signal.Fatal)
	}

	if err := env.service.HandleSignal(context.Background(), testUserA, testFamily1, Signal{
		VoiceSessionID: sessionID,
		Type:           SignalICE,
		NegotiationID:  "negotiation-bad-ice",
		Candidate:      &CandidateValue{Value: &Candidate{Candidate: "candidate:bogus"}},
	}); err != nil {
		t.Fatalf("stale candidate: %v", err)
	}
	// A stale answer is discarded rather than closing the session.
	if err := env.service.HandleSignal(context.Background(), testUserA, testFamily1, Signal{
		VoiceSessionID: sessionID,
		Type:           SignalAnswer,
		NegotiationID:  "negotiation-stale-answer",
		SDP:            "v=0\r\n",
	}); err != nil {
		t.Fatalf("stale answer: %v", err)
	}
	assertNoError(t, alice)
}

func TestSFUUnknownAndExpiredSession(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	session, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{})
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	sink := newSignalSink()
	env.service.AttachConnection(testUserA, testFamily1, sink)

	unknown := "vs_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	if err := env.service.HandleSignal(ctx, testUserA, testFamily1, Signal{
		VoiceSessionID: unknown,
		Type:           SignalOffer,
		NegotiationID:  "negotiation-unknown",
		SDP:            "v=0\r\n",
	}); err != nil {
		t.Fatalf("unknown session: %v", err)
	}
	signal := sink.next(t, 2*time.Second)
	if signal.Type != SignalError || signal.Code != SignalCodeUnknownSession || signal.Fatal == nil || !*signal.Fatal {
		t.Fatalf("unknown session signal = %+v", signal)
	}

	if _, err := env.service.Leave(ctx, testUserA, false, testVoice1); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if err := env.service.HandleSignal(ctx, testUserA, testFamily1, Signal{
		VoiceSessionID: session.VoiceSessionID,
		Type:           SignalOffer,
		NegotiationID:  "negotiation-expired",
		SDP:            "v=0\r\n",
	}); err != nil {
		t.Fatalf("expired session: %v", err)
	}
	signal = sink.next(t, 2*time.Second)
	if signal.Type != SignalError || signal.Code != SignalCodeSessionExpired {
		t.Fatalf("expired session signal = %+v", signal)
	}
}

func TestSFUNegotiationConflict(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)

	env.service.mu.RLock()
	participant := env.service.sfu.participants[testUserA]
	env.service.mu.RUnlock()
	if participant == nil {
		t.Fatal("no sfu participant")
	}
	participant.mu.Lock()
	participant.pendingOfferID = "negotiation-server-outstanding"
	participant.mu.Unlock()
	t.Cleanup(func() {
		participant.mu.Lock()
		participant.pendingOfferID = ""
		participant.mu.Unlock()
	})

	alice.offer(false)
	signal := alice.waitError(t, SignalCodeNegotiationConflict)
	if signal.Fatal == nil || *signal.Fatal {
		t.Errorf("negotiation_conflict fatal = %v", signal.Fatal)
	}
}

func TestSFURateLimitAndAbuse(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	session, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{})
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	sink := newSignalSink()
	env.service.AttachConnection(testUserA, testFamily1, sink)

	candidate := &CandidateValue{Value: &Candidate{Candidate: "candidate:1 1 UDP 1 127.0.0.1 5000 typ host"}}
	limited := 0
	abuse := false
	for i := 0; i < 200; i++ {
		err := env.service.HandleSignal(ctx, testUserA, testFamily1, Signal{
			VoiceSessionID: session.VoiceSessionID,
			Type:           SignalICE,
			NegotiationID:  "negotiation-flood",
			Candidate:      candidate,
		})
		if errors.Is(err, ErrSignalRateAbuse) {
			abuse = true
			break
		}
		if err != nil {
			t.Fatalf("signal %d: %v", i, err)
		}
	}
	if !abuse {
		t.Fatal("sustained flooding did not close the connection")
	}
	for {
		select {
		case signal := <-sink.ch:
			if signal.Type == SignalError && signal.Code == SignalCodeRateLimited {
				limited++
			}
		default:
			if limited == 0 {
				t.Fatal("no rate_limited error was sent")
			}
			return
		}
	}
}

func TestSFULeaveRemovesPublisherTrack(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForRTP(t, alice, bob)

	if _, err := env.service.Leave(ctx, testUserA, false, testVoice1); err != nil {
		t.Fatalf("leave: %v", err)
	}
	bob.drainRTP()
	alice.writeAudio(10)
	select {
	case <-bob.gotRTP:
		t.Fatal("bob received RTP after alice left")
	case <-time.After(700 * time.Millisecond):
	}
}

func TestSFUSpeakingTransitions(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeer(t, env, testUserA, testFamily1, testVoice1)
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForRTP(t, alice, bob)

	// Allow a speaking transition to be observed by the publisher.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("no voice.speaking event")
		case <-ticker.C:
		}
		for _, event := range env.publisher.snapshot() {
			if event.event != EventVoiceSpeaking {
				continue
			}
			payload, ok := event.data.(Speaking)
			if ok && payload.UserID == testUserA && payload.Speaking {
				return
			}
		}
	}
}

func testOfferSDP(videoCodec string) string {
	video := ""
	if videoCodec != "" {
		video = "\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=rtpmap:96 " + videoCodec + "/90000"
	}
	return "v=0\r\n" +
		"o=- 1 1 IN IP4 127.0.0.1\r\n" +
		"s=-\r\n" +
		"c=IN IP4 0.0.0.0\r\n" +
		"t=0 0\r\n" +
		"a=group:BUNDLE 0 1\r\n" +
		"m=audio 9 UDP/TLS/RTP/SAVPF 111\r\n" +
		"a=rtpmap:111 opus/48000/2" + video + "\r\n"
}

func TestClassifyOfferSDPVideo(t *testing.T) {
	videoOn := &sfu{videoEnabled: true}
	videoOff := &sfu{videoEnabled: false}

	tests := []struct {
		name string
		sfu  *sfu
		sdp  string
		want string
	}{
		{name: "audio only", sfu: videoOn, sdp: testOfferSDP(""), want: ""},
		{name: "video vp8", sfu: videoOn, sdp: testOfferSDP("VP8"), want: ""},
		{name: "video vp9", sfu: videoOn, sdp: testOfferSDP("VP9"), want: ""},
		{name: "video h264 unsupported", sfu: videoOn, sdp: testOfferSDP("H264"), want: SignalCodeUnsupportedMedia},
		{name: "video disabled", sfu: videoOff, sdp: testOfferSDP("VP8"), want: SignalCodeUnsupportedMedia},
		{name: "video without audio", sfu: videoOn, sdp: "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nc=IN IP4 0.0.0.0\r\nt=0 0\r\na=group:BUNDLE 0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=rtpmap:96 VP8/90000\r\n", want: SignalCodeUnsupportedMedia},
		{name: "no bundle", sfu: videoOn, sdp: "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nc=IN IP4 0.0.0.0\r\nt=0 0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 111\r\na=rtpmap:111 opus/48000/2\r\n", want: SignalCodeInvalidSDP},
		{name: "malformed", sfu: videoOn, sdp: "not-sdp", want: SignalCodeInvalidSDP},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.sfu.classifyOfferSDP(tt.sdp); got != tt.want {
				t.Fatalf("classifyOfferSDP = %q, want %q", got, tt.want)
			}
		})
	}
}
