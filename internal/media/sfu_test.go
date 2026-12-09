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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"github.com/huginn/huginn-nest/internal/permissions"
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

	pc       *webrtc.PeerConnection
	mic      *webrtc.TrackLocalStaticRTP
	camera   map[string]*webrtc.TrackLocalStaticRTP
	screen   map[string]*webrtc.TrackLocalStaticRTP
	sink     *signalSink
	errors   chan Signal
	gotRTP   chan *rtp.Packet
	gotVideo chan receivedVideo
	answers  chan string

	mu         sync.Mutex
	remoteSet  bool
	offerID    string
	localNeg   string
	pendingICE []webrtc.ICECandidateInit
	offerSDP   string
	seq        uint32
	ts         uint32
	ridExt     uint8
	ridExtSet  bool
	midExt     uint8

	connected chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

type videoOptions struct {
	camera    bool
	screen    bool
	simulcast bool
}

type receivedVideo struct {
	streamID string
	trackID  string
	rid      string
	packet   *rtp.Packet
}

func newSFUTestEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := DefaultConfig()
	cfg.includeLoopback = true
	return newTestEnv(t, cfg)
}

func newHeadlessPeer(t *testing.T, env *testEnv, userID, family, channelID string) *headlessPeer {
	t.Helper()
	return newHeadlessPeerWithVideo(t, env, userID, family, channelID, videoOptions{})
}

func newHeadlessPeerWithVideo(t *testing.T, env *testEnv, userID, family, channelID string, video videoOptions) *headlessPeer {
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
		camera:    make(map[string]*webrtc.TrackLocalStaticRTP),
		screen:    make(map[string]*webrtc.TrackLocalStaticRTP),
		sink:      newSignalSink(),
		errors:    make(chan Signal, 64),
		gotRTP:    make(chan *rtp.Packet, 256),
		gotVideo:  make(chan receivedVideo, 512),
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
	if video.camera {
		p.addCamera(video.simulcast)
	}
	if video.screen {
		p.addScreen()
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
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			go p.readVideoTrack(track)
			return
		}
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

func (p *headlessPeer) addCamera(simulcast bool) {
	base, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypeVP8,
		ClockRate: 90000,
	}, "camera-"+p.userID, "voice-camera", webrtc.WithRTPStreamID("q"))
	if err != nil {
		p.t.Fatalf("client camera track: %v", err)
	}
	sender, err := p.pc.AddTrack(base)
	if err != nil {
		p.t.Fatalf("client add camera: %v", err)
	}
	p.camera["q"] = base
	if !simulcast {
		return
	}
	for _, rid := range []string{"h", "f"} {
		track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeVP8,
			ClockRate: 90000,
		}, "camera-"+p.userID, "voice-camera", webrtc.WithRTPStreamID(rid))
		if err != nil {
			p.t.Fatalf("client camera track %s: %v", rid, err)
		}
		if err := sender.AddEncoding(track); err != nil {
			p.t.Fatalf("client add camera encoding %s: %v", rid, err)
		}
		p.camera[rid] = track
	}
}

func (p *headlessPeer) addScreen() {
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypeVP8,
		ClockRate: 90000,
	}, "screen-"+p.userID, "voice-screen", webrtc.WithRTPStreamID("q"))
	if err != nil {
		p.t.Fatalf("client screen track: %v", err)
	}
	if _, err := p.pc.AddTrack(track); err != nil {
		p.t.Fatalf("client add screen: %v", err)
	}
	p.screen["q"] = track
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

func (p *headlessPeer) readVideoTrack(track *webrtc.TrackRemote) {
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		select {
		case p.gotVideo <- receivedVideo{
			streamID: track.StreamID(),
			trackID:  track.ID(),
			rid:      track.RID(),
			packet:   packet,
		}:
		default:
		}
	}
}

// writeVideo writes one RTP packet to every camera or screen layer. The first
// payload byte identifies the source layer so tests can observe which layer was
// forwarded.
func (p *headlessPeer) writeVideo(target map[string]*webrtc.TrackLocalStaticRTP, packets int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	simulcast := len(target) > 1
	for i := 0; i < packets; i++ {
		p.seq++
		p.ts += 3000
		for rid, track := range target {
			marker := byte(videoLayerRank(rid))
			header := rtp.Header{
				Version:        2,
				PayloadType:    96,
				SequenceNumber: uint16(p.seq),
				Timestamp:      p.ts,
				SSRC:           0x5678,
			}
			if simulcast {
				if !p.ridExtSet {
					p.ridExt = p.findExtension("sdes:rtp-stream-id")
					p.midExt = p.findExtension("sdes:mid")
					p.ridExtSet = true
				}
				if p.ridExt != 0 {
					_ = header.SetExtension(p.ridExt, []byte(rid))
				}
				if p.midExt != 0 {
					if mid := p.midFor(track); mid != "" {
						_ = header.SetExtension(p.midExt, []byte(mid))
					}
				}
			}
			_ = track.WriteRTP(&rtp.Packet{
				Header:  header,
				Payload: []byte{marker, 0x10, byte(i)},
			})
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *headlessPeer) findExtension(match string) uint8 {
	description := p.pc.LocalDescription()
	if description == nil {
		return 0
	}
	for _, line := range strings.Split(description.SDP, "\r\n") {
		if !strings.HasPrefix(line, "a=extmap:") || !strings.Contains(line, match) {
			continue
		}
		var id uint8
		if _, err := fmt.Sscanf(line, "a=extmap:%d", &id); err == nil {
			return id
		}
	}
	return 0
}

func (p *headlessPeer) midFor(track *webrtc.TrackLocalStaticRTP) string {
	for _, transceiver := range p.pc.GetTransceivers() {
		sender := transceiver.Sender()
		if sender == nil {
			continue
		}
		sent := sender.Track()
		if sent == nil {
			continue
		}
		if sent.ID() == track.ID() && sent.StreamID() == track.StreamID() {
			return transceiver.Mid()
		}
	}
	return ""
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

func (p *headlessPeer) sendREMB(ssrc uint32, bitrate float32) error {
	return p.pc.WriteRTCP([]rtcp.Packet{
		&rtcp.ReceiverEstimatedMaximumBitrate{
			SenderSSRC: ssrc,
			Bitrate:    bitrate,
			SSRCs:      []uint32{ssrc},
		},
	})
}

func (p *headlessPeer) drainVideo() {
	for {
		select {
		case <-p.gotVideo:
		default:
			return
		}
	}
}

func waitForVideoMarker(t *testing.T, sender *headlessPeer, target map[string]*webrtc.TrackLocalStaticRTP, receiver *headlessPeer, marker byte) receivedVideo {
	t.Helper()
	receiver.drainVideo()
	deadline := time.Now().Add(sfuTestTimeout)
	for time.Now().Before(deadline) {
		sender.writeVideo(target, 4)
		for {
			select {
			case video := <-receiver.gotVideo:
				if len(video.packet.Payload) > 0 && video.packet.Payload[0] == marker {
					return video
				}
			default:
				goto next
			}
		}
	next:
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not receive video marker %d from %s", receiver.userID, marker, sender.userID)
	return receivedVideo{}
}

func assertNoVideo(t *testing.T, sender *headlessPeer, target map[string]*webrtc.TrackLocalStaticRTP, receiver *headlessPeer) {
	t.Helper()
	receiver.drainVideo()
	sender.writeVideo(target, 10)
	select {
	case video := <-receiver.gotVideo:
		t.Fatalf("%s received video from %s while forwarding was disabled: %+v", receiver.userID, sender.userID, video)
	case <-time.After(700 * time.Millisecond):
	}
}

func TestSFUVideoCameraForwarding(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)

	video := waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))
	if video.packet.Timestamp == 0 {
		t.Error("forwarded video timestamp is zero")
	}
}

func TestSFUVideoScreenShareIsSeparateSource(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true, screen: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)

	marker := byte(videoLayerRank("q"))
	camera := waitForVideoMarker(t, alice, alice.camera, bob, marker)
	screen := waitForVideoMarker(t, alice, alice.screen, bob, marker)
	if camera.trackID == screen.trackID {
		t.Fatalf("camera and screen used the same outgoing track %q", camera.trackID)
	}
}

func TestSFUVideoSimulcastLayerSelection(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true, simulcast: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)

	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("f")))

	env.service.sfu.mu.Lock()
	bobParticipant := env.service.sfu.participants[testUserB]
	env.service.sfu.mu.Unlock()
	if bobParticipant == nil {
		t.Fatal("bob has no SFU participant")
	}
	env.service.sfu.setVideoBudget(bobParticipant, 200_000)
	low := waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	if err := bob.sendREMB(low.packet.SSRC, 2_000_000); err != nil {
		t.Fatalf("send REMB: %v", err)
	}
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("f")))
}

func TestSFUVideoLateSubscriberReceivesSource(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true})
	alice.waitConnected(t)

	// Publish before any subscriber exists so the source is created by the
	// publisher's initial negotiation.
	deadline := time.Now().Add(sfuTestTimeout)
	for {
		alice.writeVideo(alice.camera, 4)
		env.service.sfu.mu.Lock()
		participant := env.service.sfu.participants[testUserA]
		sources := 0
		if participant != nil {
			participant.mu.Lock()
			sources = len(participant.videoSources)
			participant.mu.Unlock()
		}
		env.service.sfu.mu.Unlock()
		if sources > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("publisher video source was not created")
		}
		time.Sleep(20 * time.Millisecond)
	}

	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))
}

func TestSFUVideoLeaveRemovesForwarding(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	if _, err := env.service.Leave(ctx, testUserA, false, testVoice1); err != nil {
		t.Fatalf("leave: %v", err)
	}
	bob.drainVideo()
	alice.writeVideo(alice.camera, 10)
	select {
	case video := <-bob.gotVideo:
		t.Fatalf("bob received video after alice left: %+v", video)
	case <-time.After(700 * time.Millisecond):
	}
}

func TestRewriteVideoHeaderAcrossLayerSwitch(t *testing.T) {
	forward := &videoForward{selectedRID: "f"}
	packet := func(seq uint16, ts uint32) *rtp.Packet {
		return &rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: ts}}
	}

	out := rewriteVideoHeader(forward, "f", packet(100, 9000))
	if out == nil || out.SequenceNumber != 100 || out.Timestamp != 9000 {
		t.Fatalf("first packet = %+v", out)
	}
	// Two packets of the same video frame share a timestamp.
	out = rewriteVideoHeader(forward, "f", packet(101, 9000))
	if out.SequenceNumber != 101 || out.Timestamp != 9000 {
		t.Fatalf("same-frame packet = %+v", out)
	}
	out = rewriteVideoHeader(forward, "f", packet(102, 12000))
	if out.SequenceNumber != 102 || out.Timestamp != 12000 {
		t.Fatalf("third packet = %+v", out)
	}

	// A different layer has an unrelated sequence and timestamp base.
	if out := rewriteVideoHeader(forward, "q", packet(5000, 777000)); out != nil {
		t.Fatalf("unselected layer was forwarded: %+v", out)
	}
	forward.selectedRID = "q"
	out = rewriteVideoHeader(forward, "q", packet(5000, 777000))
	if out.SequenceNumber != 103 {
		t.Errorf("post-switch sequence = %d, want 103", out.SequenceNumber)
	}
	if out.Timestamp != 15000 {
		t.Errorf("post-switch timestamp = %d, want 15000", out.Timestamp)
	}
	out = rewriteVideoHeader(forward, "q", packet(5001, 780000))
	if out.SequenceNumber != 104 || out.Timestamp != 18000 {
		t.Errorf("post-switch packet = %+v", out)
	}
}

func TestVideoMaxRankHysteresis(t *testing.T) {
	if got := videoMaxRank(200_000, 0); got != 1 {
		t.Errorf("200 kbps from unknown = %d, want 1", got)
	}
	if got := videoMaxRank(500_000, 1); got != 2 {
		t.Errorf("500 kbps from 1 = %d, want 2", got)
	}
	if got := videoMaxRank(1_100_000, 2); got != 2 {
		t.Errorf("1.1 Mbps from 2 = %d, want 2 (upgrade margin)", got)
	}
	if got := videoMaxRank(1_300_000, 2); got != 3 {
		t.Errorf("1.3 Mbps from 2 = %d, want 3", got)
	}
	if got := videoMaxRank(900_000, 3); got != 2 {
		t.Errorf("900 kbps from 3 = %d, want 2 (immediate downgrade)", got)
	}
	if got := videoMaxRank(300_000, 2); got != 1 {
		t.Errorf("300 kbps from 2 = %d, want 1", got)
	}
	if got := videoMaxRank(0, 1); got != 3 {
		t.Errorf("unknown budget = %d, want 3", got)
	}
}

func TestVideoSourceBestLayer(t *testing.T) {
	layer := func(rid string) *videoLayer {
		return &videoLayer{rid: rid, track: &webrtc.TrackRemote{}}
	}
	source := &videoSource{layers: map[string]*videoLayer{
		"q": layer("q"),
		"h": layer("h"),
		"f": layer("f"),
	}}
	for rank, want := range map[int]string{3: "f", 2: "h", 1: "q", 0: "q"} {
		rid, _ := source.bestLayer(rank)
		if rid != want {
			t.Errorf("bestLayer(%d) = %q, want %q", rank, rid, want)
		}
	}

	single := &videoSource{layers: map[string]*videoLayer{"h": layer("h")}}
	if rid, _ := single.bestLayer(1); rid != "h" {
		t.Errorf("single-layer fallback = %q, want h", rid)
	}
}

func TestSFUVideoPerSubscriberLayers(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true, simulcast: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	carol := newHeadlessPeer(t, env, testUserC, testFamily1, testVoice1)
	carol.waitConnected(t)

	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("f")))
	waitForVideoMarker(t, alice, alice.camera, carol, byte(videoLayerRank("f")))

	env.service.sfu.mu.Lock()
	bobParticipant := env.service.sfu.participants[testUserB]
	carolParticipant := env.service.sfu.participants[testUserC]
	env.service.sfu.mu.Unlock()
	if bobParticipant == nil || carolParticipant == nil {
		t.Fatal("missing SFU participants")
	}
	env.service.sfu.setVideoBudget(bobParticipant, 200_000)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	carolParticipant.mu.Lock()
	selected := ""
	for _, entry := range carolParticipant.outTracks {
		if entry.video != nil && entry.video.source.publisher.userID == testUserA {
			entry.video.mu.Lock()
			selected = entry.video.selectedRID
			entry.video.mu.Unlock()
		}
	}
	carolParticipant.mu.Unlock()
	if selected != "f" {
		t.Fatalf("carol selected RID = %q, want f", selected)
	}
	waitForVideoMarker(t, alice, alice.camera, carol, byte(videoLayerRank("f")))
}

func TestRequestKeyframeRateLimit(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	sf := &sfu{now: func() time.Time { return now }}
	source := &videoSource{
		publisher: &sfuParticipant{},
		layers:    map[string]*videoLayer{"f": {rid: "f", track: &webrtc.TrackRemote{}}},
	}
	layer := source.layers["f"]

	sf.requestKeyframe(source, layer)
	first := source.lastPLI
	if first.IsZero() {
		t.Fatal("first keyframe request was not recorded")
	}
	sf.requestKeyframe(source, layer)
	if !source.lastPLI.Equal(first) {
		t.Fatal("second keyframe request inside the rate-limit window was not suppressed")
	}

	now = now.Add(1100 * time.Millisecond)
	sf.requestKeyframe(source, layer)
	if !source.lastPLI.After(first) {
		t.Fatal("keyframe request after the window was suppressed")
	}
}

func setResolve(t *testing.T, env *testEnv, fn func(userID string) permissions.Set) {
	t.Helper()
	env.auth.mu.Lock()
	defer env.auth.mu.Unlock()
	if fn == nil {
		env.auth.resolve = nil
		return
	}
	env.auth.resolve = func(userID string, _ bool, _ string) (permissions.Set, error) {
		return fn(userID), nil
	}
}

func TestSFUVideoRequiresStreamPermission(t *testing.T) {
	env := newSFUTestEnv(t)
	setResolve(t, env, func(userID string) permissions.Set {
		if userID == testUserA {
			return permissions.All &^ permissions.Stream
		}
		return permissions.All
	})

	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)

	waitForRTP(t, alice, bob)
	assertNoVideo(t, alice, alice.camera, bob)
}

func TestSFUVideoStreamLossStopsForwardingAndClearsState(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	watch := true
	stream := true
	if _, err := env.service.Update(ctx, testUserA, false, testVoice1, UpdateRequest{SelfVideo: &watch, SelfStream: &stream}); err != nil {
		t.Fatalf("set video flags: %v", err)
	}

	setResolve(t, env, func(userID string) permissions.Set {
		if userID == testUserA {
			return permissions.All &^ permissions.Stream
		}
		return permissions.All
	})
	env.service.Reconcile(ctx)

	assertNoVideo(t, alice, alice.camera, bob)

	deadline := time.Now().Add(3 * time.Second)
	for {
		found := false
		for _, event := range env.publisher.snapshot() {
			if event.event != EventVoiceState {
				continue
			}
			state, ok := event.data.(VoiceState)
			if ok && state.UserID == testUserA && state.ChannelID != nil && !state.SelfVideo && !state.SelfStream {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no voice.state clearing self_video/self_stream")
		}
		time.Sleep(20 * time.Millisecond)
	}

	setResolve(t, env, nil)
	env.service.Reconcile(ctx)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))
}

func TestSFUVideoIgnoresAudioMuteAndDeafen(t *testing.T) {
	env := newSFUTestEnv(t)
	ctx := context.Background()
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	selfDeaf := true
	if _, err := env.service.Update(ctx, testUserB, false, testVoice1, UpdateRequest{SelfDeaf: &selfDeaf}); err != nil {
		t.Fatalf("self deafen: %v", err)
	}
	assertNoRTP(t, alice, bob)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	selfDeaf = false
	if _, err := env.service.Update(ctx, testUserB, false, testVoice1, UpdateRequest{SelfDeaf: &selfDeaf}); err != nil {
		t.Fatalf("self undeafen: %v", err)
	}
	serverDeaf := true
	if _, err := env.service.Moderate(ctx, testUserB, true, testVoice1, testUserB, ModerationRequest{ServerDeaf: &serverDeaf}); err != nil {
		t.Fatalf("server deafen: %v", err)
	}
	assertNoRTP(t, alice, bob)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	serverMute := true
	if _, err := env.service.Moderate(ctx, testUserB, true, testVoice1, testUserA, ModerationRequest{ServerMute: &serverMute}); err != nil {
		t.Fatalf("server mute: %v", err)
	}
	assertNoRTP(t, alice, bob)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))
}

func TestSFUVideoShutdownCleansSFU(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true, screen: true})
	alice.waitConnected(t)
	bob := newHeadlessPeer(t, env, testUserB, testFamily1, testVoice1)
	bob.waitConnected(t)
	waitForVideoMarker(t, alice, alice.camera, bob, byte(videoLayerRank("q")))

	env.service.Shutdown(context.Background())

	env.service.sfu.mu.Lock()
	participants := len(env.service.sfu.participants)
	channels := len(env.service.sfu.channels)
	env.service.sfu.mu.Unlock()
	if participants != 0 || channels != 0 {
		t.Fatalf("after shutdown participants=%d channels=%d, want 0/0", participants, channels)
	}
}

func waitForPublisherVideoMarker(t *testing.T, sender *headlessPeer, target map[string]*webrtc.TrackLocalStaticRTP, receiver *headlessPeer, publisherID string, marker byte) receivedVideo {
	t.Helper()
	deadline := time.Now().Add(sfuTestTimeout)
	for time.Now().Before(deadline) {
		sender.writeVideo(target, 3)
		for {
			select {
			case video := <-receiver.gotVideo:
				if !strings.Contains(video.trackID, publisherID) {
					continue
				}
				if len(video.packet.Payload) > 0 && video.packet.Payload[0] == marker {
					return video
				}
			default:
				goto next
			}
		}
	next:
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not receive marker %d for publisher %s", receiver.userID, marker, publisherID)
	return receivedVideo{}
}

func TestSFUVideoMultiPeerMixedPublishers(t *testing.T) {
	env := newSFUTestEnv(t)
	alice := newHeadlessPeerWithVideo(t, env, testUserA, testFamily1, testVoice1, videoOptions{camera: true, simulcast: true})
	alice.waitConnected(t)
	bob := newHeadlessPeerWithVideo(t, env, testUserB, testFamily1, testVoice1, videoOptions{camera: true})
	bob.waitConnected(t)
	carol := newHeadlessPeer(t, env, testUserC, testFamily1, testVoice1)
	carol.waitConnected(t)
	dave := newHeadlessPeerWithVideo(t, env, "usr_01ARZ3NDEKTSV4RRFFQ69G5FAY", testFamily1, testVoice1, videoOptions{})
	dave.waitConnected(t)

	carol.drainVideo()
	dave.drainVideo()
	waitForPublisherVideoMarker(t, alice, alice.camera, carol, testUserA, byte(videoLayerRank("f")))
	waitForPublisherVideoMarker(t, bob, bob.camera, carol, testUserB, byte(videoLayerRank("q")))
	waitForPublisherVideoMarker(t, alice, alice.camera, dave, testUserA, byte(videoLayerRank("f")))
	waitForPublisherVideoMarker(t, bob, bob.camera, dave, testUserB, byte(videoLayerRank("q")))

	env.service.sfu.mu.Lock()
	carolParticipant := env.service.sfu.participants[testUserC]
	env.service.sfu.mu.Unlock()
	if carolParticipant == nil {
		t.Fatal("carol has no SFU participant")
	}
	env.service.sfu.setVideoBudget(carolParticipant, 200_000)

	waitForPublisherVideoMarker(t, alice, alice.camera, carol, testUserA, byte(videoLayerRank("q")))
	waitForPublisherVideoMarker(t, alice, alice.camera, dave, testUserA, byte(videoLayerRank("f")))
	waitForPublisherVideoMarker(t, bob, bob.camera, carol, testUserB, byte(videoLayerRank("q")))
	waitForPublisherVideoMarker(t, bob, bob.camera, dave, testUserB, byte(videoLayerRank("q")))
}
