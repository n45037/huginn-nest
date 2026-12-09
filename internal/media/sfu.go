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
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"

	"github.com/huginn/huginn-nest/internal/id"
)

const (
	sfuSilenceTimeout    = 500 * time.Millisecond
	sfuSpeakingInterval  = 200 * time.Millisecond
	signalBucketCapacity = 40
	signalBucketRate     = 20 // tokens per second
	signalAbuseStrikes   = 25
	sfuSpeakingQueueSize = 64
)

// SignalSender delivers a server-initiated VOICE_SIGNAL to one gateway
// connection. Implementations must not block; a false result means the
// connection is gone and the signal was dropped.
type SignalSender interface {
	SendVoiceSignal(signal Signal) bool
}

type speakingNotice struct {
	channelID string
	userID    string
	sessionID string
	speaking  bool
}

type sfu struct {
	api          *webrtc.API
	logger       *slog.Logger
	now          func() time.Time
	videoEnabled bool
	onSpeaking   func(channelID, userID string, speaking bool)
	onFatal      func(userID, sessionID string)

	mu           sync.Mutex
	channels     map[string]*sfuChannel
	participants map[string]*sfuParticipant

	speakingCh chan speakingNotice
	done       chan struct{}
	closeOnce  sync.Once
	wg         sync.WaitGroup

	audioPackets atomic.Uint64
	videoPackets atomic.Uint64
}

type sfuStats struct {
	AudioPackets uint64
	VideoPackets uint64
}

func (sf *sfu) stats() sfuStats {
	if sf == nil {
		return sfuStats{}
	}
	return sfuStats{
		AudioPackets: sf.audioPackets.Load(),
		VideoPackets: sf.videoPackets.Load(),
	}
}

type sfuChannel struct {
	id string

	mu           sync.RWMutex
	participants map[string]*sfuParticipant
}

type participantFlags struct {
	selfMute      bool
	selfDeaf      bool
	serverMute    bool
	serverDeaf    bool
	speakAllowed  bool
	streamAllowed bool
}

type subscriberTrack struct {
	track  *webrtc.TrackLocalStaticRTP
	sender *webrtc.RTPSender
	video  *videoForward
}

// videoForward is the per-subscriber state for one publisher video source.
// selectedRID is the simulcast layer currently forwarded to this subscriber.
type videoForward struct {
	mu          sync.Mutex
	source      *videoSource
	selectedRID string

	seq      uint16
	seqSet   bool
	lastTS   uint32
	tsSet    bool
	tsOffset int64
	lastIn   uint32
	inSet    bool
	delta    uint32
	layer    string
}

// videoLayer is one simulcast encoding or a single non-simulcast track.
type videoLayer struct {
	rid   string
	track *webrtc.TrackRemote
}

// videoSource is one logical video m-line from a publisher. Simulcast layers
// share the m-line, so they share a source. Camera and screen share are
// separate m-lines and therefore separate sources.
type videoSource struct {
	key       string
	codec     webrtc.RTPCodecCapability
	publisher *sfuParticipant

	mu      sync.Mutex
	layers  map[string]*videoLayer
	lastPLI time.Time
}

func (s *videoSource) putLayer(layer *videoLayer) *videoLayer {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.layers[layer.rid]
	s.layers[layer.rid] = layer
	return old
}

func (s *videoSource) removeLayer(layer *videoLayer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.layers[layer.rid] != layer {
		return false
	}
	delete(s.layers, layer.rid)
	return true
}

func (s *videoSource) empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.layers) == 0
}

func (s *videoSource) layer(rid string) *videoLayer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.layers[rid]
}

// bestLayer returns the highest available layer not above maxRank. Unknown
// RIDs and a RID-less single track are treated as full quality.
func (s *videoSource) bestLayer(maxRank int) (string, *videoLayer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.layers) == 0 {
		return "", nil
	}
	var best *videoLayer
	bestRank := -1
	fallback := ""
	fallbackRank := 100
	for rid, layer := range s.layers {
		rank := videoLayerRank(rid)
		if rank <= maxRank && (best == nil || rank > bestRank || (rank == bestRank && rid < best.rid)) {
			best = layer
			bestRank = rank
		}
		if rank < fallbackRank || (rank == fallbackRank && rid < fallback) {
			fallback = rid
			fallbackRank = rank
		}
	}
	if best != nil {
		return best.rid, best
	}
	return fallback, s.layers[fallback]
}

func videoLayerRank(rid string) int {
	switch rid {
	case "q":
		return 1
	case "h":
		return 2
	case "f", "":
		return 3
	default:
		return 2
	}
}

type signalLimiter struct {
	tokens  float64
	last    time.Time
	strikes int
}

func (l *signalLimiter) allow(now time.Time) (allowed, abuse bool) {
	if l.last.IsZero() {
		l.last = now
		l.tokens = signalBucketCapacity
	}
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens = math.Min(signalBucketCapacity, l.tokens+elapsed*signalBucketRate)
		l.last = now
	}
	if l.tokens < 1 {
		l.strikes++
		return false, l.strikes >= signalAbuseStrikes
	}
	l.tokens--
	l.strikes = 0
	return true, false
}

type sfuParticipant struct {
	sf        *sfu
	sessionID string
	userID    string
	channel   *sfuChannel

	opMu           sync.Mutex // serializes SDP offer/answer operations
	mu             sync.Mutex
	pc             *webrtc.PeerConnection
	sender         SignalSender
	closed         bool
	initialized    bool
	pendingOfferID string
	pendingLocal   bool
	pendingRemote  string
	localUfrag     string
	outTracks      map[string]*subscriberTrack
	published      *webrtc.TrackRemote
	videoSources   map[string]*videoSource
	limiter        signalLimiter
	limitedAt      time.Time // guarded by p.mu; suppresses rate_limited floods

	selfMute      atomic.Bool
	selfDeaf      atomic.Bool
	serverMute    atomic.Bool
	serverDeaf    atomic.Bool
	speakAllowed  atomic.Bool
	streamAllowed atomic.Bool
	videoRank     atomic.Int32

	lastRTP    atomic.Int64
	speaking   atomic.Bool
	speakingAt time.Time // owned by the sfu speaking goroutine

	negotiateCh chan struct{}
	stop        chan struct{}
	workerDone  chan struct{}
}

func newSFU(cfg Config, logger *slog.Logger, onSpeaking func(channelID, userID string, speaking bool)) (*sfu, error) {
	mediaEngine := &webrtc.MediaEngine{}
	codec := webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeOpus,
			ClockRate:   48000,
			Channels:    2,
			SDPFmtpLine: opusFmtp(cfg.Opus),
		},
		PayloadType: 111,
	}
	if err := mediaEngine.RegisterCodec(codec, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, fmt.Errorf("media: register opus: %w", err)
	}
	if cfg.VideoEnabled {
		videoFeedback := []webrtc.RTCPFeedback{
			{Type: "goog-remb"},
			{Type: "ccm", Parameter: "fir"},
			{Type: "nack"},
			{Type: "nack", Parameter: "pli"},
		}
		videoCodecs := []webrtc.RTPCodecParameters{
			{
				RTPCodecCapability: webrtc.RTPCodecCapability{
					MimeType:     webrtc.MimeTypeVP8,
					ClockRate:    90000,
					RTCPFeedback: videoFeedback,
				},
				PayloadType: 96,
			},
			{
				RTPCodecCapability: webrtc.RTPCodecCapability{
					MimeType:    webrtc.MimeTypeRTX,
					ClockRate:   90000,
					SDPFmtpLine: "apt=96",
				},
				PayloadType: 97,
			},
			{
				RTPCodecCapability: webrtc.RTPCodecCapability{
					MimeType:     webrtc.MimeTypeVP9,
					ClockRate:    90000,
					SDPFmtpLine:  "profile-id=0",
					RTCPFeedback: videoFeedback,
				},
				PayloadType: 98,
			},
			{
				RTPCodecCapability: webrtc.RTPCodecCapability{
					MimeType:    webrtc.MimeTypeRTX,
					ClockRate:   90000,
					SDPFmtpLine: "apt=98",
				},
				PayloadType: 99,
			},
		}
		for _, videoCodec := range videoCodecs {
			if err := mediaEngine.RegisterCodec(videoCodec, webrtc.RTPCodecTypeVideo); err != nil {
				return nil, fmt.Errorf("media: register %s: %w", videoCodec.MimeType, err)
			}
		}
	}

	setting := webrtc.SettingEngine{}
	setting.SetNetworkTypes([]webrtc.NetworkType{
		webrtc.NetworkTypeUDP4,
		webrtc.NetworkTypeUDP6,
		webrtc.NetworkTypeTCP4,
		webrtc.NetworkTypeTCP6,
	})
	setting.SetICETimeouts(10*time.Second, 20*time.Second, 2*time.Second)
	if cfg.UDPPortMin != 0 {
		if err := setting.SetEphemeralUDPPortRange(cfg.UDPPortMin, cfg.UDPPortMax); err != nil {
			return nil, fmt.Errorf("media: UDP port range: %w", err)
		}
	}
	if cfg.PublicIP != "" {
		if err := setting.SetICEAddressRewriteRules(webrtc.ICEAddressRewriteRule{
			External:        []string{cfg.PublicIP},
			AsCandidateType: webrtc.ICECandidateTypeHost,
			Mode:            webrtc.ICEAddressRewriteReplace,
		}); err != nil {
			return nil, fmt.Errorf("media: public IP rewrite: %w", err)
		}
	}
	if cfg.includeLoopback {
		setting.SetIncludeLoopbackCandidate(true)
	}

	api := webrtc.NewAPI(
		webrtc.WithMediaEngine(mediaEngine),
		webrtc.WithSettingEngine(setting),
	)
	sf := &sfu{
		api:          api,
		logger:       logger,
		now:          time.Now,
		videoEnabled: cfg.VideoEnabled,
		onSpeaking:   onSpeaking,
		channels:     make(map[string]*sfuChannel),
		participants: make(map[string]*sfuParticipant),
		speakingCh:   make(chan speakingNotice, sfuSpeakingQueueSize),
		done:         make(chan struct{}),
	}
	sf.wg.Add(1)
	go sf.speakingLoop()
	return sf, nil
}

func opusFmtp(policy OpusPolicy) string {
	parts := []string{"minptime=10"}
	if policy.Channels > 1 {
		parts = append(parts, "stereo=1")
	}
	if policy.FEC {
		parts = append(parts, "useinbandfec=1")
	}
	if policy.DTX {
		parts = append(parts, "usedtx=1")
	}
	return strings.Join(parts, ";")
}

// prepareParticipant creates the PeerConnection before the session becomes
// visible, so a join can fail without destroying an existing session.
func (sf *sfu) prepareParticipant(channelID, userID, sessionID string, sender SignalSender, flags participantFlags) (*sfuParticipant, error) {
	p := &sfuParticipant{
		sf:           sf,
		sessionID:    sessionID,
		userID:       userID,
		sender:       sender,
		outTracks:    make(map[string]*subscriberTrack),
		videoSources: make(map[string]*videoSource),
		negotiateCh:  make(chan struct{}, 1),
		stop:         make(chan struct{}),
		workerDone:   make(chan struct{}),
	}
	p.applyFlags(flags)

	pc, err := sf.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, fmt.Errorf("media: create peer connection: %w", err)
	}
	p.pc = pc
	pc.OnICECandidate(p.onICECandidate)
	pc.OnTrack(func(track *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			go sf.acceptVideoTrack(p, receiver, track)
			return
		}
		go sf.acceptTrack(p, track)
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateFailed:
			sf.logger.Warn("voice peer connection failed",
				"channel_id", channelID,
				"user_id", userID,
				"session_id", sessionID,
			)
		case webrtc.PeerConnectionStateConnected:
			sf.logger.Debug("voice peer connection connected",
				"channel_id", channelID,
				"user_id", userID,
				"session_id", sessionID,
			)
		}
	})
	return p, nil
}

func (sf *sfu) commitParticipant(p *sfuParticipant, channelID string) {
	sf.mu.Lock()
	ch := sf.channels[channelID]
	if ch == nil {
		ch = &sfuChannel{id: channelID, participants: make(map[string]*sfuParticipant)}
		sf.channels[channelID] = ch
	}
	p.channel = ch
	sf.participants[p.userID] = p
	sf.mu.Unlock()

	ch.mu.Lock()
	ch.participants[p.userID] = p
	ch.mu.Unlock()

	go p.negotiationLoop()
}

// removeParticipant closes the participant's PeerConnection and detaches its
// published track from every subscriber. It is safe to call twice.
func (sf *sfu) removeParticipant(userID, sessionID string) {
	sf.mu.Lock()
	p := sf.participants[userID]
	if p == nil || p.sessionID != sessionID {
		sf.mu.Unlock()
		return
	}
	delete(sf.participants, userID)
	ch := p.channel

	p.mu.Lock()
	p.closed = true
	p.sender = nil
	pc := p.pc
	p.mu.Unlock()
	close(p.stop)
	if pc != nil {
		_ = pc.Close()
	}
	<-p.workerDone

	ch.mu.Lock()
	delete(ch.participants, userID)
	empty := len(ch.participants) == 0
	ch.mu.Unlock()
	if empty {
		delete(sf.channels, ch.id)
	}
	sf.mu.Unlock()

	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		subscribers = append(subscribers, sub)
	}
	ch.mu.RUnlock()
	for _, sub := range subscribers {
		sub.removePublisherTracks(userID)
		sub.triggerNegotiation()
	}
}

func (sf *sfu) updateFlags(userID, sessionID string, flags participantFlags) {
	sf.mu.Lock()
	p := sf.participants[userID]
	sf.mu.Unlock()
	if p == nil || p.sessionID != sessionID {
		return
	}
	p.applyFlags(flags)
}

func (sf *sfu) setSender(userID, sessionID string, sender SignalSender) {
	sf.mu.Lock()
	p := sf.participants[userID]
	sf.mu.Unlock()
	if p == nil || p.sessionID != sessionID {
		return
	}
	p.mu.Lock()
	hadSender := p.sender != nil
	p.sender = sender
	p.mu.Unlock()
	if sender != nil && !hadSender {
		p.triggerNegotiation()
	}
}

// handleSignal applies a client signal. Validation of the wire shape happens
// before this call; this layer owns session lookup, rate limiting, and SDP/ICE
// state.
func (sf *sfu) handleSignal(userID, sessionID string, signal Signal) error {
	sf.mu.Lock()
	p := sf.participants[userID]
	sf.mu.Unlock()
	if p == nil || p.sessionID != sessionID {
		return ErrSignalSessionGone
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrSignalSessionGone
	}
	allowed, abuse := p.limiter.allow(sf.now())
	sender := p.sender
	now := sf.now()
	notify := !allowed && now.Sub(p.limitedAt) >= time.Second
	if notify {
		p.limitedAt = now
	}
	p.mu.Unlock()
	if !allowed {
		if abuse {
			return ErrSignalRateAbuse
		}
		if notify {
			p.sendError(sender, SignalCodeRateLimited, false)
		}
		return nil
	}

	switch signal.Type {
	case SignalOffer:
		return sf.applyOffer(p, signal)
	case SignalAnswer:
		return sf.applyAnswer(p, signal)
	case SignalICE:
		return sf.applyICE(p, signal)
	default:
		return ErrMalformedSignal
	}
}

func (sf *sfu) applyOffer(p *sfuParticipant, signal Signal) error {
	if code := sf.classifyOfferSDP(signal.SDP); code != "" {
		p.sendError(p.currentSender(), code, false)
		return nil
	}

	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrSignalSessionGone
	}
	if p.pendingOfferID != "" {
		sender := p.sender
		p.mu.Unlock()
		p.sendError(sender, SignalCodeNegotiationConflict, false)
		return nil
	}
	pc := p.pc
	sender := p.sender
	p.mu.Unlock()

	offer := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: signal.SDP}
	if err := pc.SetRemoteDescription(offer); err != nil {
		p.sendError(sender, SignalCodeInvalidSDP, false)
		return nil
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		p.sendError(sender, SignalCodeInternal, true)
		return nil
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrSignalSessionGone
	}
	p.localUfrag = ufragFromSDP(answer.SDP)
	p.pendingRemote = signal.NegotiationID
	firstAnswer := !p.initialized
	p.initialized = true
	p.mu.Unlock()

	if err := pc.SetLocalDescription(answer); err != nil {
		p.sendError(sender, SignalCodeInternal, true)
		return nil
	}
	p.sendSignal(sender, Signal{
		VoiceSessionID: p.sessionID,
		Type:           SignalAnswer,
		NegotiationID:  signal.NegotiationID,
		SDP:            answer.SDP,
	})

	if firstAnswer && sf.syncSubscriptions(p) {
		p.triggerNegotiation()
	}
	return nil
}

func (sf *sfu) applyAnswer(p *sfuParticipant, signal Signal) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrSignalSessionGone
	}
	if p.pendingOfferID == "" || p.pendingOfferID != signal.NegotiationID {
		// A stale or unknown answer is discarded, not an error.
		p.mu.Unlock()
		return nil
	}
	pc := p.pc
	sender := p.sender
	p.mu.Unlock()

	answer := webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: signal.SDP}
	if err := pc.SetRemoteDescription(answer); err != nil {
		p.sendError(sender, SignalCodeInvalidSDP, true)
		sf.endSession(p)
		return nil
	}

	p.mu.Lock()
	if p.pendingOfferID == signal.NegotiationID {
		p.pendingOfferID = ""
	}
	p.pendingRemote = signal.NegotiationID
	again := p.pendingLocal
	p.pendingLocal = false
	p.mu.Unlock()
	if again {
		p.triggerNegotiation()
	}
	return nil
}

func (sf *sfu) applyICE(p *sfuParticipant, signal Signal) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrSignalSessionGone
	}
	if signal.NegotiationID != p.pendingRemote {
		// A candidate for a stale negotiation is discarded.
		p.mu.Unlock()
		return nil
	}
	pc := p.pc
	sender := p.sender
	p.mu.Unlock()

	init := webrtc.ICECandidateInit{}
	if signal.Candidate != nil && signal.Candidate.Value != nil {
		value := signal.Candidate.Value
		init.Candidate = value.Candidate
		init.SDPMid = value.SDPMid
		init.SDPMLineIndex = value.SDPMLineIndex
		init.UsernameFragment = value.UsernameFragment
	}
	if err := pc.AddICECandidate(init); err != nil {
		p.sendError(sender, SignalCodeInvalidCandidate, false)
	}
	return nil
}

func (sf *sfu) acceptTrack(p *sfuParticipant, track *webrtc.TrackRemote) {
	if track.Kind() != webrtc.RTPCodecTypeAudio || track.Codec().MimeType != webrtc.MimeTypeOpus {
		return
	}
	p.mu.Lock()
	if p.closed || p.published != nil {
		p.mu.Unlock()
		return
	}
	p.published = track
	p.mu.Unlock()

	sf.propagateTrack(p, track)

	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		sf.forwardRTP(p, packet)
	}
}

func (sf *sfu) acceptVideoTrack(p *sfuParticipant, receiver *webrtc.RTPReceiver, track *webrtc.TrackRemote) {
	if !sf.videoEnabled {
		drainTrack(track)
		return
	}
	switch track.Codec().MimeType {
	case webrtc.MimeTypeVP8, webrtc.MimeTypeVP9:
	default:
		drainTrack(track)
		return
	}

	sourceKey := videoSourceKey(receiver, track)
	layer := &videoLayer{rid: track.RID(), track: track}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		drainTrack(track)
		return
	}
	source := p.videoSources[sourceKey]
	created := source == nil
	if created {
		source = &videoSource{
			key:       sourceKey,
			codec:     track.Codec().RTPCodecCapability,
			publisher: p,
			layers:    make(map[string]*videoLayer),
		}
		p.videoSources[sourceKey] = source
	}
	p.mu.Unlock()

	source.putLayer(layer)
	if created {
		sf.propagateVideoSource(p, source)
	} else {
		sf.refreshSourceSelections(p, source)
	}

	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			sf.dropVideoLayer(p, source, layer)
			return
		}
		if !p.streamAllowed.Load() {
			continue
		}
		sf.forwardVideo(p, source, layer, packet)
	}
}

func drainTrack(track *webrtc.TrackRemote) {
	for {
		if _, _, err := track.ReadRTP(); err != nil {
			return
		}
	}
}

func videoSourceKey(receiver *webrtc.RTPReceiver, track *webrtc.TrackRemote) string {
	if receiver != nil {
		if transceiver := receiver.RTPTransceiver(); transceiver != nil {
			if mid := transceiver.Mid(); mid != "" {
				return mid
			}
		}
	}
	return track.StreamID() + "/" + track.ID()
}

func (sf *sfu) propagateTrack(publisher *sfuParticipant, track *webrtc.TrackRemote) {
	codec := track.Codec().RTPCodecCapability
	ch := publisher.channel
	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		if sub != publisher {
			subscribers = append(subscribers, sub)
		}
	}
	ch.mu.RUnlock()

	for _, sub := range subscribers {
		if sub.addSubscriberTrack(publisher.userID, codec) {
			sub.triggerNegotiation()
		}
	}
}

func (sf *sfu) propagateVideoSource(publisher *sfuParticipant, source *videoSource) {
	ch := publisher.channel
	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		if sub != publisher {
			subscribers = append(subscribers, sub)
		}
	}
	ch.mu.RUnlock()

	for _, sub := range subscribers {
		if sub.addSubscriberVideoTrack(publisher.userID, source) {
			sub.triggerNegotiation()
		}
	}
}

func (sf *sfu) refreshSourceSelections(publisher *sfuParticipant, source *videoSource) {
	ch := publisher.channel
	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		subscribers = append(subscribers, sub)
	}
	ch.mu.RUnlock()

	for _, sub := range subscribers {
		sub.mu.Lock()
		entries := make([]*subscriberTrack, 0, len(sub.outTracks))
		for _, entry := range sub.outTracks {
			if entry.video != nil && entry.video.source == source {
				entries = append(entries, entry)
			}
		}
		sub.mu.Unlock()
		for _, entry := range entries {
			sf.refreshVideoSelection(sub, entry)
		}
	}
}

func (sf *sfu) dropVideoLayer(publisher *sfuParticipant, source *videoSource, layer *videoLayer) {
	if !source.removeLayer(layer) {
		return
	}
	if !source.empty() {
		sf.refreshSourceSelections(publisher, source)
		return
	}

	publisher.mu.Lock()
	if publisher.videoSources[source.key] == source {
		delete(publisher.videoSources, source.key)
	}
	publisher.mu.Unlock()

	ch := publisher.channel
	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		subscribers = append(subscribers, sub)
	}
	ch.mu.RUnlock()
	for _, sub := range subscribers {
		sub.removeVideoSourceTracks(publisher.userID, source.key)
	}
}

// syncSubscriptions attaches every published track in the channel to a newly
// negotiated subscriber.
func (sf *sfu) syncSubscriptions(subscriber *sfuParticipant) bool {
	ch := subscriber.channel
	ch.mu.RLock()
	publishers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, pub := range ch.participants {
		if pub != subscriber {
			publishers = append(publishers, pub)
		}
	}
	ch.mu.RUnlock()

	added := false
	for _, pub := range publishers {
		pub.mu.Lock()
		track := pub.published
		sources := make([]*videoSource, 0, len(pub.videoSources))
		for _, source := range pub.videoSources {
			sources = append(sources, source)
		}
		pub.mu.Unlock()
		if track != nil {
			if subscriber.addSubscriberTrack(pub.userID, track.Codec().RTPCodecCapability) {
				added = true
			}
		}
		for _, source := range sources {
			if subscriber.addSubscriberVideoTrack(pub.userID, source) {
				added = true
			}
		}
	}
	return added
}

func (sf *sfu) forwardRTP(publisher *sfuParticipant, packet *rtp.Packet) {
	if !publisher.audible() {
		return
	}
	sf.markSpeaking(publisher)

	ch := publisher.channel
	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		if sub != publisher {
			subscribers = append(subscribers, sub)
		}
	}
	ch.mu.RUnlock()

	for _, sub := range subscribers {
		if sub.selfDeaf.Load() || sub.serverDeaf.Load() {
			continue
		}
		sub.mu.Lock()
		entry := sub.outTracks[audioOutKey(publisher.userID)]
		sub.mu.Unlock()
		if entry == nil {
			continue
		}
		// WriteRTP rewrites SSRC and payload type per binding.
		if err := entry.track.WriteRTP(packet); err == nil {
			sf.audioPackets.Add(1)
		}
	}
}

// forwardVideo writes one selected simulcast layer to each subscriber. The
// publisher's STREAM permission is re-checked per packet so a live revocation
// stops video without waiting for a renegotiation.
func (sf *sfu) forwardVideo(publisher *sfuParticipant, source *videoSource, layer *videoLayer, packet *rtp.Packet) {
	if !publisher.streamAllowed.Load() {
		return
	}

	ch := publisher.channel
	ch.mu.RLock()
	subscribers := make([]*sfuParticipant, 0, len(ch.participants))
	for _, sub := range ch.participants {
		if sub != publisher {
			subscribers = append(subscribers, sub)
		}
	}
	ch.mu.RUnlock()

	for _, sub := range subscribers {
		sub.mu.Lock()
		entry := sub.outTracks[videoOutKey(publisher.userID, source.key)]
		sub.mu.Unlock()
		if entry == nil || entry.video == nil {
			continue
		}
		if entry.writeVideoPacket(layer.rid, packet) {
			sf.videoPackets.Add(1)
		}
	}
}

// writeVideoPacket rewrites sequence numbers and timestamps so switching
// layers stays contiguous for the subscriber, then writes under the same lock
// so a layer switch cannot interleave an old-layer packet after a new one.
// Incoming header extensions are not forwarded; the outgoing sender
// interceptors add what the subscriber negotiated.
func (entry *subscriberTrack) writeVideoPacket(layerRID string, packet *rtp.Packet) bool {
	forward := entry.video
	forward.mu.Lock()
	defer forward.mu.Unlock()
	out := rewriteVideoHeader(forward, layerRID, packet)
	if out == nil {
		return false
	}
	// WriteRTP rewrites SSRC and payload type per binding.
	return entry.track.WriteRTP(out) == nil
}

// rewriteVideoHeader maps one source packet onto the subscriber's outgoing
// sequence and timestamp timeline. The caller must hold forward.mu.
func rewriteVideoHeader(forward *videoForward, layerRID string, packet *rtp.Packet) *rtp.Packet {
	if forward.selectedRID != layerRID {
		return nil
	}

	out := &rtp.Packet{
		Header:      packet.Header.Clone(),
		Payload:     packet.Payload,
		PaddingSize: packet.PaddingSize,
	}
	out.Extension = false
	out.Extensions = nil
	out.CSRC = nil

	if !forward.seqSet {
		forward.seq = packet.SequenceNumber
		forward.seqSet = true
	} else {
		forward.seq++
	}
	out.SequenceNumber = forward.seq

	if !forward.tsSet {
		forward.lastTS = packet.Timestamp
		forward.tsSet = true
		forward.lastIn = packet.Timestamp
		forward.inSet = true
		forward.layer = layerRID
	} else if forward.layer != layerRID {
		delta := forward.delta
		if delta == 0 {
			delta = 3000
		}
		next := forward.lastTS + delta
		forward.tsOffset = int64(next) - int64(packet.Timestamp)
		forward.lastTS = next
		forward.lastIn = packet.Timestamp
		forward.inSet = true
		forward.layer = layerRID
	} else {
		if forward.inSet && packet.Timestamp > forward.lastIn {
			forward.delta = packet.Timestamp - forward.lastIn
		}
		next := uint32(int64(packet.Timestamp) + forward.tsOffset) //nolint:gosec // RTP timestamps are 32-bit and wrap.
		if next < forward.lastTS {
			next = forward.lastTS
		}
		forward.lastTS = next
		forward.lastIn = packet.Timestamp
	}
	out.Timestamp = forward.lastTS
	return out
}

func (sf *sfu) markSpeaking(p *sfuParticipant) {
	p.lastRTP.Store(sf.now().UnixNano())
	if p.speaking.CompareAndSwap(false, true) {
		sf.notifySpeaking(p, true)
	}
}

func (sf *sfu) notifySpeaking(p *sfuParticipant, speaking bool) {
	select {
	case sf.speakingCh <- speakingNotice{
		channelID: p.channel.id,
		userID:    p.userID,
		sessionID: p.sessionID,
		speaking:  speaking,
	}:
	default:
	}
}

func (sf *sfu) speakingLoop() {
	defer sf.wg.Done()
	ticker := time.NewTicker(sfuSpeakingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-sf.done:
			return
		case notice := <-sf.speakingCh:
			sf.emitSpeaking(notice)
		case <-ticker.C:
			sf.expireSpeaking()
		}
	}
}

func (sf *sfu) emitSpeaking(notice speakingNotice) {
	sf.mu.Lock()
	p := sf.participants[notice.userID]
	sf.mu.Unlock()
	if p == nil || p.sessionID != notice.sessionID {
		return
	}
	if notice.speaking && !p.audible() {
		return
	}
	now := sf.now()
	if notice.speaking && !p.speakingAt.IsZero() && now.Sub(p.speakingAt) < sfuSilenceTimeout/2 {
		return
	}
	p.speakingAt = now
	if sf.onSpeaking != nil {
		sf.onSpeaking(notice.channelID, notice.userID, notice.speaking)
	}
}

func (sf *sfu) expireSpeaking() {
	now := sf.now().UnixNano()
	sf.mu.Lock()
	participants := make([]*sfuParticipant, 0, len(sf.participants))
	for _, p := range sf.participants {
		participants = append(participants, p)
	}
	sf.mu.Unlock()

	for _, p := range participants {
		if !p.speaking.Load() {
			continue
		}
		if now-p.lastRTP.Load() < int64(sfuSilenceTimeout) {
			continue
		}
		if p.speaking.CompareAndSwap(true, false) {
			sf.notifySpeaking(p, false)
		}
	}
}

func (sf *sfu) endSession(p *sfuParticipant) {
	sf.logger.Warn("voice signaling failed",
		"channel_id", p.channel.id,
		"user_id", p.userID,
		"session_id", p.sessionID,
	)
	if sf.onFatal != nil {
		sf.onFatal(p.userID, p.sessionID)
	}
}

func (sf *sfu) close() {
	sf.closeOnce.Do(func() {
		close(sf.done)
		sf.wg.Wait()
	})
}

func (p *sfuParticipant) applyFlags(flags participantFlags) {
	p.selfMute.Store(flags.selfMute)
	p.selfDeaf.Store(flags.selfDeaf)
	p.serverMute.Store(flags.serverMute)
	p.serverDeaf.Store(flags.serverDeaf)
	p.speakAllowed.Store(flags.speakAllowed)
	p.streamAllowed.Store(flags.streamAllowed)
}

// audible reports whether this participant's published audio may be forwarded
// and announced as speaking.
func (p *sfuParticipant) audible() bool {
	return p.speakAllowed.Load() && !p.serverMute.Load() && !p.selfMute.Load()
}

func (p *sfuParticipant) currentSender() SignalSender {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sender
}

func audioOutKey(publisherID string) string {
	return "a:" + publisherID
}

func videoOutKey(publisherID, sourceKey string) string {
	return "v:" + publisherID + ":" + sourceKey
}

func isPublisherOutKey(key, publisherID string) bool {
	if key == audioOutKey(publisherID) {
		return true
	}
	return strings.HasPrefix(key, "v:"+publisherID+":")
}

func (p *sfuParticipant) addSubscriberTrack(publisherID string, codec webrtc.RTPCodecCapability) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	key := audioOutKey(publisherID)
	if _, ok := p.outTracks[key]; ok {
		return false
	}
	track, err := webrtc.NewTrackLocalStaticRTP(codec, "audio-"+publisherID, "voice")
	if err != nil {
		return false
	}
	sender, err := p.pc.AddTrack(track)
	if err != nil {
		return false
	}
	p.outTracks[key] = &subscriberTrack{track: track, sender: sender}
	return true
}

func (p *sfuParticipant) addSubscriberVideoTrack(publisherID string, source *videoSource) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	key := videoOutKey(publisherID, source.key)
	if _, ok := p.outTracks[key]; ok {
		p.mu.Unlock()
		return false
	}
	track, err := webrtc.NewTrackLocalStaticRTP(source.codec, "video-"+publisherID+"-"+source.key, "voice")
	if err != nil {
		p.mu.Unlock()
		return false
	}
	sender, err := p.pc.AddTrack(track)
	if err != nil {
		p.mu.Unlock()
		return false
	}
	entry := &subscriberTrack{
		track:  track,
		sender: sender,
		video:  &videoForward{source: source},
	}
	p.outTracks[key] = entry
	p.mu.Unlock()

	p.sf.refreshVideoSelection(p, entry)
	go p.sf.readVideoRTCP(p, entry)
	return true
}

func (p *sfuParticipant) removePublisherTracks(publisherID string) {
	p.mu.Lock()
	removed := make([]*subscriberTrack, 0, len(p.outTracks))
	for key, entry := range p.outTracks {
		if isPublisherOutKey(key, publisherID) {
			delete(p.outTracks, key)
			removed = append(removed, entry)
		}
	}
	pc := p.pc
	p.mu.Unlock()
	if len(removed) == 0 || pc == nil {
		return
	}
	for _, entry := range removed {
		_ = pc.RemoveTrack(entry.sender)
	}
	p.triggerNegotiation()
}

func (p *sfuParticipant) removeVideoSourceTracks(publisherID, sourceKey string) {
	p.mu.Lock()
	key := videoOutKey(publisherID, sourceKey)
	entry := p.outTracks[key]
	delete(p.outTracks, key)
	pc := p.pc
	p.mu.Unlock()
	if entry == nil {
		return
	}
	if pc != nil {
		_ = pc.RemoveTrack(entry.sender)
	}
	p.triggerNegotiation()
}

func (sf *sfu) refreshVideoSelection(subscriber *sfuParticipant, entry *subscriberTrack) {
	if entry == nil || entry.video == nil || entry.video.source == nil {
		return
	}
	maxRank := int(subscriber.videoRank.Load())
	if maxRank == 0 {
		maxRank = 3
	}
	rid, layer := entry.video.source.bestLayer(maxRank)

	entry.video.mu.Lock()
	changed := entry.video.selectedRID != rid
	entry.video.selectedRID = rid
	entry.video.mu.Unlock()
	if changed {
		sf.requestKeyframe(entry.video.source, layer)
	}
}

func videoMaxRank(budgetBPS int64, currentRank int) int {
	if budgetBPS <= 0 {
		return 3
	}
	if currentRank <= 0 {
		currentRank = 3
	}
	down := 3
	switch {
	case budgetBPS < 350_000:
		down = 1
	case budgetBPS < 1_000_000:
		down = 2
	}
	if down <= currentRank {
		return down
	}
	// Raise only with a margin so a budget hovering at a threshold does not
	// flap between layers on every report.
	switch down {
	case 2:
		if budgetBPS >= 420_000 {
			return 2
		}
	case 3:
		if budgetBPS >= 1_200_000 {
			return 3
		}
	}
	return currentRank
}

func (sf *sfu) setVideoBudget(subscriber *sfuParticipant, budgetBPS int64) {
	rank := videoMaxRank(budgetBPS, int(subscriber.videoRank.Load()))
	subscriber.videoRank.Store(int32(rank)) //nolint:gosec // videoMaxRank returns 1..3.
	subscriber.mu.Lock()
	entries := make([]*subscriberTrack, 0, len(subscriber.outTracks))
	for _, entry := range subscriber.outTracks {
		if entry.video != nil {
			entries = append(entries, entry)
		}
	}
	subscriber.mu.Unlock()
	for _, entry := range entries {
		sf.refreshVideoSelection(subscriber, entry)
	}
}

func (sf *sfu) requestKeyframe(source *videoSource, layer *videoLayer) {
	if source == nil || layer == nil || layer.track == nil {
		return
	}
	now := sf.now()
	source.mu.Lock()
	if !source.lastPLI.IsZero() && now.Sub(source.lastPLI) < time.Second {
		source.mu.Unlock()
		return
	}
	source.lastPLI = now
	publisher := source.publisher
	source.mu.Unlock()

	publisher.mu.Lock()
	pc := publisher.pc
	closed := publisher.closed
	publisher.mu.Unlock()
	if pc == nil || closed {
		return
	}
	_ = pc.WriteRTCP([]rtcp.Packet{
		&rtcp.PictureLossIndication{MediaSSRC: uint32(layer.track.SSRC())},
	})
}

func (sf *sfu) readVideoRTCP(subscriber *sfuParticipant, entry *subscriberTrack) {
	for {
		packets, _, err := entry.sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, packet := range packets {
			switch packet := packet.(type) {
			case *rtcp.ReceiverEstimatedMaximumBitrate:
				sf.setVideoBudget(subscriber, int64(packet.Bitrate))
			case *rtcp.PictureLossIndication:
				sf.requestForwardedKeyframe(entry)
			case *rtcp.FullIntraRequest:
				sf.requestForwardedKeyframe(entry)
			}
		}
	}
}

func (sf *sfu) requestForwardedKeyframe(entry *subscriberTrack) {
	if entry == nil || entry.video == nil || entry.video.source == nil {
		return
	}
	entry.video.mu.Lock()
	rid := entry.video.selectedRID
	entry.video.mu.Unlock()
	if layer := entry.video.source.layer(rid); layer != nil {
		sf.requestKeyframe(entry.video.source, layer)
	}
}

func (p *sfuParticipant) triggerNegotiation() {
	select {
	case p.negotiateCh <- struct{}{}:
	default:
	}
}

func (p *sfuParticipant) negotiationLoop() {
	defer close(p.workerDone)
	for {
		select {
		case <-p.stop:
			return
		case <-p.negotiateCh:
			p.negotiate()
		}
	}
}

func (p *sfuParticipant) negotiate() {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	sender := p.sender
	if sender == nil {
		p.pendingLocal = true
		p.mu.Unlock()
		return
	}
	if !p.initialized || p.pendingOfferID != "" {
		p.pendingLocal = true
		p.mu.Unlock()
		return
	}
	p.pendingLocal = false
	pc := p.pc
	p.mu.Unlock()

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		p.sendError(sender, SignalCodeInternal, true)
		return
	}
	negotiationID, err := id.New("neg")
	if err != nil {
		p.sendError(sender, SignalCodeInternal, true)
		return
	}

	p.mu.Lock()
	if p.closed || p.pendingOfferID != "" {
		p.pendingLocal = true
		p.mu.Unlock()
		return
	}
	p.localUfrag = ufragFromSDP(offer.SDP)
	p.pendingOfferID = negotiationID
	p.mu.Unlock()

	if err := pc.SetLocalDescription(offer); err != nil {
		p.mu.Lock()
		if p.pendingOfferID == negotiationID {
			p.pendingOfferID = ""
		}
		p.mu.Unlock()
		p.sendError(sender, SignalCodeInternal, true)
		return
	}
	p.sendSignal(sender, Signal{
		VoiceSessionID: p.sessionID,
		Type:           SignalOffer,
		NegotiationID:  negotiationID,
		SDP:            offer.SDP,
	})
}

func (p *sfuParticipant) onICECandidate(candidate *webrtc.ICECandidate) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	sender := p.sender
	ufrag := p.localUfrag
	negotiationID := p.pendingOfferID
	if negotiationID == "" {
		negotiationID = p.pendingRemote
	}
	p.mu.Unlock()
	if sender == nil || negotiationID == "" {
		return
	}

	if candidate == nil {
		p.sendSignal(sender, Signal{
			VoiceSessionID: p.sessionID,
			Type:           SignalICE,
			NegotiationID:  negotiationID,
			Candidate:      &CandidateValue{},
		})
		return
	}
	init := candidate.ToJSON()
	var usernameFragment *string
	if ufrag != "" {
		value := ufrag
		usernameFragment = &value
	}
	p.sendSignal(sender, Signal{
		VoiceSessionID: p.sessionID,
		Type:           SignalICE,
		NegotiationID:  negotiationID,
		Candidate: &CandidateValue{Value: &Candidate{
			Candidate:        init.Candidate,
			SDPMid:           init.SDPMid,
			SDPMLineIndex:    init.SDPMLineIndex,
			UsernameFragment: usernameFragment,
		}},
	})
}

func (p *sfuParticipant) sendSignal(sender SignalSender, signal Signal) {
	if sender == nil {
		return
	}
	sender.SendVoiceSignal(signal)
}

func (p *sfuParticipant) sendError(sender SignalSender, code string, fatal bool) {
	p.sendSignal(sender, errorSignal(p.sessionID, code, fatal))
}

func errorSignal(sessionID, code string, fatal bool) Signal {
	return Signal{
		VoiceSessionID: sessionID,
		Type:           SignalError,
		Code:           code,
		Message:        signalErrorMessage(code),
		Fatal:          &fatal,
	}
}

func signalErrorMessage(code string) string {
	switch code {
	case SignalCodeInvalidSDP:
		return "The SDP could not be applied."
	case SignalCodeInvalidCandidate:
		return "The ICE candidate could not be applied."
	case SignalCodeUnknownSession:
		return "The voice session is not active."
	case SignalCodeSessionExpired:
		return "The voice session has ended."
	case SignalCodeNegotiationConflict:
		return "The server has an outstanding offer; retry after the answer."
	case SignalCodeUnsupportedMedia:
		return "The offer requests media this nest cannot accept."
	case SignalCodeRateLimited:
		return "Too many voice signals; back off and retry."
	default:
		return "The server failed to apply the signal."
	}
}

// classifyOfferSDP performs the checks that let the SFU return the documented
// signaling code instead of an opaque Pion failure. It never rewrites SDP.
//
// Audio is mandatory and must offer Opus. Video sections are accepted only
// when video is enabled and at least one baseline codec is present; a video
// section from a publisher without STREAM is accepted here and dropped later,
// so a permission problem does not break the whole audio session.
func (sf *sfu) classifyOfferSDP(raw string) string {
	var description sdp.SessionDescription
	if err := description.UnmarshalString(raw); err != nil {
		return SignalCodeInvalidSDP
	}
	if _, ok := description.Attribute("group"); !ok {
		return SignalCodeInvalidSDP
	}
	opus := false
	for _, section := range description.MediaDescriptions {
		if section.MediaName.Port.Value == 0 {
			continue
		}
		switch section.MediaName.Media {
		case "audio":
			for _, attribute := range section.Attributes {
				if attribute.Key == "rtpmap" && strings.Contains(strings.ToLower(attribute.Value), "opus/48000") {
					opus = true
				}
			}
		case "video":
			if !sf.videoEnabled {
				return SignalCodeUnsupportedMedia
			}
			supported := false
			for _, attribute := range section.Attributes {
				if attribute.Key != "rtpmap" {
					continue
				}
				value := strings.ToLower(attribute.Value)
				if strings.Contains(value, "vp8/90000") || strings.Contains(value, "vp9/90000") {
					supported = true
				}
			}
			if !supported {
				return SignalCodeUnsupportedMedia
			}
		}
	}
	if !opus {
		return SignalCodeUnsupportedMedia
	}
	return ""
}

func ufragFromSDP(raw string) string {
	var description sdp.SessionDescription
	if err := description.UnmarshalString(raw); err != nil {
		return ""
	}
	for _, section := range description.MediaDescriptions {
		if value, ok := section.Attribute("ice-ufrag"); ok {
			return value
		}
	}
	return ""
}
