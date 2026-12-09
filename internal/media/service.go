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
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // coturn REST credentials require HMAC-SHA1.
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	defaultMaxParticipants = 50
	defaultReconcilePeriod = 30 * time.Second
	defaultTURNTTL         = time.Hour
	expiredSessionTTL      = 10 * time.Minute
)

var iceURLPattern = regexp.MustCompile(`^(stun|stuns|turn|turns):[^\s]+$`)

// ChannelStore looks up channels for voice session validation.
type ChannelStore interface {
	GetChannel(ctx context.Context, channelID string) (store.Channel, error)
}

// Authorizer resolves channel permissions and role authority.
type Authorizer interface {
	Resolve(ctx context.Context, userID string, isOwner bool, channelID string) (permissions.Set, error)
	Authority(ctx context.Context, userID string, isOwner bool) (permissions.Authority, error)
}

// Publisher fans voice events out to channel viewers.
type Publisher interface {
	PublishChannel(channelID, event string, data any) error
}

// Config configures the media subsystem.
type Config struct {
	// Enabled gates joins and VOICE_SIGNAL. Roster reads stay available.
	Enabled bool
	// VideoEnabled registers video codecs and accepts camera and screen
	// tracks. It has no effect when Enabled is false.
	VideoEnabled bool
	// STUNURLs and TURNURLs are advertised to clients. TURN requires Secret.
	STUNURLs          []string
	TURNURLs          []string
	TURNSecret        string
	TURNCredentialTTL time.Duration
	// PublicIP sets a 1:1 NAT mapping for host candidates.
	PublicIP string
	// UDPPortMin and UDPPortMax constrain the ICE UDP port range. Zero means
	// the operating system chooses ephemeral ports.
	UDPPortMin uint16
	UDPPortMax uint16
	// MaxParticipants is the per-channel SFU capacity.
	MaxParticipants int
	// Opus is the advertised audio policy.
	Opus OpusPolicy
	// ReconcileInterval is how often live sessions re-check permissions.
	ReconcileInterval time.Duration

	Channels   ChannelStore
	Authorizer Authorizer
	Publisher  Publisher
	Logger     *slog.Logger
	Now        func() time.Time

	// includeLoopback exposes 127.0.0.1 ICE candidates. It exists for loopback
	// tests and single-host deployments; production leaves it false.
	includeLoopback bool
}

// DefaultConfig returns the baseline media configuration.
func DefaultConfig() Config {
	return Config{
		Enabled:      true,
		VideoEnabled: true,
		Opus: OpusPolicy{
			SampleRateHz:    48000,
			Channels:        2,
			FrameDurationMS: 20,
			MaxBitrateBPS:   64000,
			DTX:             true,
			FEC:             true,
		},
		MaxParticipants:   defaultMaxParticipants,
		TURNCredentialTTL: defaultTURNTTL,
		ReconcileInterval: defaultReconcilePeriod,
	}
}

type voiceSession struct {
	id            string
	userID        string
	isOwner       bool
	familyID      string
	channelID     string
	selfMute      bool
	selfDeaf      bool
	selfVideo     bool
	selfStream    bool
	serverMute    bool
	serverDeaf    bool
	speakAllowed  bool
	streamAllowed bool
}

// Service owns the in-memory voice roster. Sessions are ephemeral: a restart
// ends every session, which the protocol permits.
type Service struct {
	cfg    Config
	logger *slog.Logger
	now    func() time.Time
	sfu    *sfu

	mu          sync.RWMutex
	sessions    map[string]*voiceSession            // user ID
	channels    map[string]map[string]*voiceSession // channel ID -> user ID
	expired     map[string]time.Time                // voice session ID -> forget time
	connections map[string]map[string]SignalSender  // user ID -> family ID
}

// New builds the media service.
func New(cfg Config) (*Service, error) {
	if cfg.Channels == nil {
		return nil, errors.New("media: channel store is required")
	}
	if cfg.Authorizer == nil {
		return nil, errors.New("media: authorizer is required")
	}
	if cfg.MaxParticipants == 0 {
		cfg.MaxParticipants = defaultMaxParticipants
	}
	if cfg.Opus.SampleRateHz == 0 {
		cfg.Opus.SampleRateHz = 48000
	}
	if cfg.Opus.Channels == 0 {
		cfg.Opus.Channels = 2
	}
	if cfg.Opus.FrameDurationMS == 0 {
		cfg.Opus.FrameDurationMS = 20
	}
	if cfg.Opus.MaxBitrateBPS == 0 {
		cfg.Opus.MaxBitrateBPS = 64000
	}
	if cfg.TURNCredentialTTL <= 0 {
		cfg.TURNCredentialTTL = defaultTURNTTL
	}
	if cfg.ReconcileInterval <= 0 {
		cfg.ReconcileInterval = defaultReconcilePeriod
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	service := &Service{
		cfg:         cfg,
		logger:      cfg.Logger,
		now:         cfg.Now,
		sessions:    make(map[string]*voiceSession),
		channels:    make(map[string]map[string]*voiceSession),
		expired:     make(map[string]time.Time),
		connections: make(map[string]map[string]SignalSender),
	}
	if cfg.Enabled {
		sf, err := newSFU(cfg, cfg.Logger, service.publishSpeaking)
		if err != nil {
			return nil, err
		}
		sf.onFatal = service.endSession
		service.sfu = sf
	}
	return service, nil
}

func validateConfig(cfg Config) error {
	var errs []error
	if cfg.MaxParticipants < 2 || cfg.MaxParticipants > 1000 {
		errs = append(errs, errors.New("media: max participants must be between 2 and 1000"))
	}
	switch cfg.Opus.Channels {
	case 1, 2:
	default:
		errs = append(errs, errors.New("media: opus channels must be 1 or 2"))
	}
	switch cfg.Opus.FrameDurationMS {
	case 10, 20, 40, 60:
	default:
		errs = append(errs, errors.New("media: opus frame duration must be 10, 20, 40, or 60 ms"))
	}
	if cfg.Opus.SampleRateHz != 48000 {
		errs = append(errs, errors.New("media: opus sample rate must be 48000"))
	}
	if cfg.Opus.MaxBitrateBPS < 6000 || cfg.Opus.MaxBitrateBPS > 510000 {
		errs = append(errs, errors.New("media: opus max bitrate must be between 6000 and 510000"))
	}
	for _, raw := range cfg.STUNURLs {
		if !iceURLPattern.MatchString(raw) || (!strings.HasPrefix(raw, "stun:") && !strings.HasPrefix(raw, "stuns:")) {
			errs = append(errs, fmt.Errorf("media: invalid STUN URL %q", raw))
		}
	}
	for _, raw := range cfg.TURNURLs {
		if !iceURLPattern.MatchString(raw) || (!strings.HasPrefix(raw, "turn:") && !strings.HasPrefix(raw, "turns:")) {
			errs = append(errs, fmt.Errorf("media: invalid TURN URL %q", raw))
		}
	}
	if len(cfg.TURNURLs) > 0 && len(cfg.TURNSecret) < 16 {
		errs = append(errs, errors.New("media: TURN secret must be at least 16 characters when TURN URLs are configured"))
	}
	if cfg.PublicIP != "" {
		if ip := net.ParseIP(cfg.PublicIP); ip == nil {
			errs = append(errs, fmt.Errorf("media: public IP %q is not a valid address", cfg.PublicIP))
		}
	}
	if (cfg.UDPPortMin == 0) != (cfg.UDPPortMax == 0) {
		errs = append(errs, errors.New("media: UDP port minimum and maximum must both be set or both be zero"))
	}
	if cfg.UDPPortMin != 0 {
		if cfg.UDPPortMax < cfg.UDPPortMin {
			errs = append(errs, errors.New("media: UDP port maximum must not be below the minimum"))
		}
		if cfg.UDPPortMin < 1024 {
			errs = append(errs, errors.New("media: UDP port range must start at or above 1024"))
		}
	}
	return errors.Join(errs...)
}

// SetPublisher wires the gateway publisher after construction. It must be
// called before the service starts serving requests.
func (s *Service) SetPublisher(publisher Publisher) {
	if s == nil {
		return
	}
	s.cfg.Publisher = publisher
}

// Enabled reports whether joins and signaling are enabled.
func (s *Service) Enabled() bool {
	return s != nil && s.cfg.Enabled
}

// VideoEnabled reports whether video tracks are advertised and forwarded.
func (s *Service) VideoEnabled() bool {
	return s != nil && s.cfg.Enabled && s.cfg.VideoEnabled
}

// Stats is a point-in-time voice snapshot for metrics.
type Stats struct {
	Participants int
	Channels     int
	AudioPackets uint64
	VideoPackets uint64
}

// Stats returns voice participant, channel, and forwarded-packet counters.
func (s *Service) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	s.mu.RLock()
	participants := len(s.sessions)
	channels := len(s.channels)
	s.mu.RUnlock()
	sfuSnapshot := s.sfu.stats()
	return Stats{
		Participants: participants,
		Channels:     channels,
		AudioPackets: sfuSnapshot.AudioPackets,
		VideoPackets: sfuSnapshot.VideoPackets,
	}
}

// Policy returns the advertised media policy.
func (s *Service) Policy() MediaPolicy {
	if s == nil {
		return MediaPolicy{}
	}
	return s.policy()
}

func (s *Service) policy() MediaPolicy {
	videoCodecs := []string{}
	if s.VideoEnabled() {
		videoCodecs = append(videoCodecs, "vp8", "vp9")
	}
	return MediaPolicy{
		AudioCodecs:     []string{"opus"},
		VideoCodecs:     videoCodecs,
		Opus:            s.cfg.Opus,
		MaxParticipants: s.cfg.MaxParticipants,
	}
}

// Join creates, updates, or moves the caller's voice session.
//
// The channel and family identifiers are cloned before they are stored:
// Fiber's route parameters may reference a reusable request buffer, and a
// voice session outlives the request that created it.
func (s *Service) Join(ctx context.Context, userID string, isOwner bool, familyID, channelID string, request JoinRequest) (Session, bool, error) {
	channelID = strings.Clone(channelID)
	familyID = strings.Clone(familyID)
	resolved, err := s.resolve(ctx, userID, isOwner, channelID)
	if err != nil {
		return Session{}, false, err
	}
	if !resolved.Has(permissions.ViewChannel) {
		return Session{}, false, domain.ErrNotFound
	}
	if !s.cfg.Enabled {
		return Session{}, false, unavailable("disabled")
	}
	channel, err := s.getChannel(ctx, channelID)
	if err != nil {
		return Session{}, false, err
	}
	if err := validateVoiceChannel(channel); err != nil {
		return Session{}, false, err
	}
	if !resolved.Has(permissions.Connect) {
		return Session{}, false, domain.ErrForbidden
	}
	if (request.SelfVideo || request.SelfStream) && !resolved.Has(permissions.Stream) {
		return Session{}, false, domain.ErrForbidden
	}

	sessionID, err := id.New("vs")
	if err != nil {
		return Session{}, false, domain.Internal(err)
	}

	s.mu.Lock()
	existing := s.sessions[userID]
	if existing != nil && existing.channelID == channelID {
		if existing.selfMute == request.SelfMute &&
			existing.selfDeaf == request.SelfDeaf &&
			existing.selfVideo == request.SelfVideo &&
			existing.selfStream == request.SelfStream {
			existing.familyID = familyID
			s.syncPermissionsLocked(existing, resolved)
			s.updateSFUFlagsLocked(existing)
			s.rebindSenderLocked(existing)
			response := s.sessionResponseLocked(existing)
			s.mu.Unlock()
			return response, false, nil
		}
		existing.familyID = familyID
		existing.selfMute = request.SelfMute
		existing.selfDeaf = request.SelfDeaf
		existing.selfVideo = request.SelfVideo
		existing.selfStream = request.SelfStream
		s.syncPermissionsLocked(existing, resolved)
		s.updateSFUFlagsLocked(existing)
		s.rebindSenderLocked(existing)
		state := stateLocked(existing, &existing.channelID)
		response := s.sessionResponseLocked(existing)
		s.mu.Unlock()
		s.publishState(channelID, state)
		return response, false, nil
	}
	if existing == nil && len(s.channels[channelID]) >= s.cfg.MaxParticipants {
		s.mu.Unlock()
		return Session{}, false, unavailable("capacity")
	}
	if existing != nil && len(s.channels[channelID]) >= s.cfg.MaxParticipants {
		s.mu.Unlock()
		return Session{}, false, unavailable("capacity")
	}

	var prepared *sfuParticipant
	if s.sfu != nil {
		prepared, err = s.sfu.prepareParticipant(channelID, userID, sessionID, s.senderLocked(userID, familyID), participantFlags{
			selfMute:      request.SelfMute,
			selfDeaf:      request.SelfDeaf,
			speakAllowed:  resolved.Has(permissions.Speak),
			streamAllowed: resolved.Has(permissions.Stream),
		})
		if err != nil {
			s.mu.Unlock()
			s.logger.Warn("voice peer connection create failed",
				"channel_id", channelID,
				"user_id", userID,
				"error", err,
			)
			return Session{}, false, unavailable("sfu_unavailable")
		}
	}

	var oldState *VoiceState
	var oldChannel string
	if existing != nil {
		oldChannel = existing.channelID
		state := stateLocked(existing, nil)
		oldState = &state
		s.removeLocked(existing)
	}

	created := &voiceSession{
		id:            sessionID,
		userID:        userID,
		isOwner:       isOwner,
		familyID:      familyID,
		channelID:     channelID,
		selfMute:      request.SelfMute,
		selfDeaf:      request.SelfDeaf,
		selfVideo:     request.SelfVideo,
		selfStream:    request.SelfStream,
		speakAllowed:  resolved.Has(permissions.Speak),
		streamAllowed: resolved.Has(permissions.Stream),
	}
	if s.channels[channelID] == nil {
		s.channels[channelID] = make(map[string]*voiceSession)
	}
	s.sessions[userID] = created
	s.channels[channelID][userID] = created
	if prepared != nil {
		s.sfu.commitParticipant(prepared, channelID)
	}
	state := stateLocked(created, &created.channelID)
	response := s.sessionResponseLocked(created)
	s.mu.Unlock()

	if oldState != nil {
		s.publishState(oldChannel, *oldState)
	}
	s.publishState(channelID, state)
	return response, true, nil
}

// Update applies a self state change to an existing session.
func (s *Service) Update(ctx context.Context, userID string, isOwner bool, channelID string, request UpdateRequest) (Session, error) {
	if request.Empty() {
		return Session{}, domain.InvalidField("body", "at least one field is required")
	}
	resolved, err := s.resolve(ctx, userID, isOwner, channelID)
	if err != nil {
		return Session{}, err
	}
	if !resolved.Has(permissions.ViewChannel) {
		return Session{}, domain.ErrNotFound
	}
	channel, err := s.getChannel(ctx, channelID)
	if err != nil {
		return Session{}, err
	}
	if err := validateVoiceChannel(channel); err != nil {
		return Session{}, err
	}
	if (request.SelfVideo != nil && *request.SelfVideo) || (request.SelfStream != nil && *request.SelfStream) {
		if !resolved.Has(permissions.Stream) {
			return Session{}, domain.ErrForbidden
		}
	}

	s.mu.Lock()
	session := s.sessions[userID]
	if session == nil || session.channelID != channelID {
		s.mu.Unlock()
		return Session{}, domain.Conflict("voice_session", channelID)
	}
	if request.SelfMute != nil {
		session.selfMute = *request.SelfMute
	}
	if request.SelfDeaf != nil {
		session.selfDeaf = *request.SelfDeaf
	}
	if request.SelfVideo != nil {
		session.selfVideo = *request.SelfVideo
	}
	if request.SelfStream != nil {
		session.selfStream = *request.SelfStream
	}
	s.syncPermissionsLocked(session, resolved)
	s.updateSFUFlagsLocked(session)
	state := stateLocked(session, &session.channelID)
	response := s.sessionResponseLocked(session)
	s.mu.Unlock()
	s.publishState(channelID, state)
	return response, nil
}

// Leave ends the caller's session in the channel. It is idempotent.
func (s *Service) Leave(ctx context.Context, userID string, isOwner bool, channelID string) (bool, error) {
	resolved, err := s.resolve(ctx, userID, isOwner, channelID)
	if err != nil {
		return false, err
	}
	if !resolved.Has(permissions.ViewChannel) {
		return false, domain.ErrNotFound
	}
	channel, err := s.getChannel(ctx, channelID)
	if err != nil {
		return false, err
	}
	if err := validateVoiceChannel(channel); err != nil {
		return false, err
	}

	s.mu.Lock()
	session := s.sessions[userID]
	if session == nil || session.channelID != channelID {
		s.mu.Unlock()
		return false, nil
	}
	state := stateLocked(session, nil)
	s.removeLocked(session)
	s.mu.Unlock()
	s.publishState(channelID, state)
	return true, nil
}

// Roster returns the channel roster. Callers must hold VIEW_CHANNEL.
func (s *Service) Roster(ctx context.Context, userID string, isOwner bool, channelID string) (Roster, error) {
	resolved, err := s.resolve(ctx, userID, isOwner, channelID)
	if err != nil {
		return Roster{}, err
	}
	if !resolved.Has(permissions.ViewChannel) {
		return Roster{}, domain.ErrNotFound
	}
	channel, err := s.getChannel(ctx, channelID)
	if err != nil {
		return Roster{}, err
	}
	if err := validateVoiceChannel(channel); err != nil {
		return Roster{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Roster{ChannelID: channelID, Participants: s.rosterLocked(channelID)}, nil
}

// Moderate applies server mute or deafen to a target in the channel.
func (s *Service) Moderate(ctx context.Context, actorID string, actorIsOwner bool, channelID, targetID string, request ModerationRequest) (VoiceState, error) {
	if request.Empty() {
		return VoiceState{}, domain.InvalidField("body", "at least one field is required")
	}
	if !userIDPattern.MatchString(targetID) {
		return VoiceState{}, domain.InvalidField("user_id", "must be a user ID with the usr_ prefix")
	}
	resolved, err := s.resolve(ctx, actorID, actorIsOwner, channelID)
	if err != nil {
		return VoiceState{}, err
	}
	if !resolved.Has(permissions.ViewChannel) {
		return VoiceState{}, domain.ErrNotFound
	}
	channel, err := s.getChannel(ctx, channelID)
	if err != nil {
		return VoiceState{}, err
	}
	if err := validateVoiceChannel(channel); err != nil {
		return VoiceState{}, err
	}
	if request.ServerMute != nil && !resolved.Has(permissions.MuteMembers) {
		return VoiceState{}, domain.ErrForbidden
	}
	if request.ServerDeaf != nil && !resolved.Has(permissions.DeafenMembers) {
		return VoiceState{}, domain.ErrForbidden
	}

	s.mu.RLock()
	target := s.sessions[targetID]
	if target == nil || target.channelID != channelID {
		s.mu.RUnlock()
		return VoiceState{}, domain.Conflict("voice_session", targetID)
	}
	targetIsOwner := target.isOwner
	s.mu.RUnlock()

	if !actorIsOwner && !resolved.Has(permissions.Administrator) {
		actorAuthority, err := s.cfg.Authorizer.Authority(ctx, actorID, actorIsOwner)
		if err != nil {
			return VoiceState{}, domain.Internal(err)
		}
		targetAuthority, err := s.cfg.Authorizer.Authority(ctx, targetID, targetIsOwner)
		if err != nil {
			return VoiceState{}, domain.Internal(err)
		}
		if actorAuthority.HighestPosition <= targetAuthority.HighestPosition {
			return VoiceState{}, domain.ErrForbidden
		}
	}

	s.mu.Lock()
	target = s.sessions[targetID]
	if target == nil || target.channelID != channelID {
		s.mu.Unlock()
		return VoiceState{}, domain.Conflict("voice_session", targetID)
	}
	if request.ServerMute != nil {
		target.serverMute = *request.ServerMute
	}
	if request.ServerDeaf != nil {
		target.serverDeaf = *request.ServerDeaf
	}
	s.updateSFUFlagsLocked(target)
	state := stateLocked(target, &target.channelID)
	s.mu.Unlock()
	s.publishState(channelID, state)
	return state, nil
}

// AttachConnection registers the gateway connection's signal sender for the
// user's refresh-token family. The v1 REST join cannot name a gateway
// connection, so the family is the binding. A later connection in the same
// family replaces the sender.
func (s *Service) AttachConnection(userID, familyID string, sender SignalSender) {
	if s == nil || sender == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.connections[userID] == nil {
		s.connections[userID] = make(map[string]SignalSender)
	}
	s.connections[userID][familyID] = sender
	if session := s.sessions[userID]; session != nil && session.familyID == familyID && s.sfu != nil {
		s.sfu.setSender(userID, session.id, sender)
	}
}

func (s *Service) senderLocked(userID, familyID string) SignalSender {
	connections := s.connections[userID]
	if connections == nil {
		return nil
	}
	return connections[familyID]
}

// HandleSignal applies a client VOICE_SIGNAL for the authenticated user and
// family. The gateway validates the wire shape first. A returned
// ErrSignalRateAbuse means the connection must close with 4009.
func (s *Service) HandleSignal(_ context.Context, userID, familyID string, signal Signal) error {
	if s == nil || s.sfu == nil {
		return ErrVoiceDisabled
	}
	if err := ValidateSignal(signal); err != nil {
		return err
	}

	s.mu.RLock()
	session := s.sessions[userID]
	sender := s.senderLocked(userID, familyID)
	_, expired := s.expired[signal.VoiceSessionID]
	s.mu.RUnlock()

	if session == nil || session.id != signal.VoiceSessionID || session.familyID != familyID {
		code := SignalCodeUnknownSession
		if expired {
			code = SignalCodeSessionExpired
		}
		if sender != nil {
			sender.SendVoiceSignal(errorSignal(signal.VoiceSessionID, code, true))
		}
		return nil
	}

	err := s.sfu.handleSignal(userID, session.id, signal)
	if errors.Is(err, ErrSignalSessionGone) {
		if sender != nil {
			sender.SendVoiceSignal(errorSignal(signal.VoiceSessionID, SignalCodeSessionExpired, true))
		}
		return nil
	}
	return err
}

// DisconnectFamily ends the user's session when a gateway connection for the
// bound refresh-token family closes. Any connection in the family counts, so
// one of several connections closing ends the session; the protocol cannot
// name a single connection.
func (s *Service) DisconnectFamily(_ context.Context, userID, familyID string) {
	s.mu.Lock()
	if connections := s.connections[userID]; connections != nil {
		delete(connections, familyID)
		if len(connections) == 0 {
			delete(s.connections, userID)
		}
	}
	session := s.sessions[userID]
	if session == nil || session.familyID != familyID {
		s.mu.Unlock()
		return
	}
	channelID := session.channelID
	state := stateLocked(session, nil)
	s.removeLocked(session)
	s.mu.Unlock()
	s.publishState(channelID, state)
}

// Reconcile re-checks permissions for every live session.
func (s *Service) Reconcile(ctx context.Context) {
	type snapshot struct {
		id         string
		userID     string
		isOwner    bool
		channelID  string
		selfVideo  bool
		selfStream bool
	}
	s.mu.RLock()
	snapshots := make([]snapshot, 0, len(s.sessions))
	for _, session := range s.sessions {
		snapshots = append(snapshots, snapshot{
			id:         session.id,
			userID:     session.userID,
			isOwner:    session.isOwner,
			channelID:  session.channelID,
			selfVideo:  session.selfVideo,
			selfStream: session.selfStream,
		})
	}
	s.mu.RUnlock()

	for _, snap := range snapshots {
		resolved, err := s.cfg.Authorizer.Resolve(ctx, snap.userID, snap.isOwner, snap.channelID)
		if err != nil {
			s.logger.Warn("voice permission reconcile failed", "user_id", snap.userID, "channel_id", snap.channelID, "error", err)
			continue
		}
		if !resolved.Has(permissions.ViewChannel) || !resolved.Has(permissions.Connect) {
			s.endIfCurrent(snap.userID, snap.id, snap.channelID)
			continue
		}
		channel, err := s.getChannel(ctx, snap.channelID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				s.endIfCurrent(snap.userID, snap.id, snap.channelID)
				continue
			}
			s.logger.Warn("voice channel reconcile failed", "channel_id", snap.channelID, "error", err)
			continue
		}
		if err := validateVoiceChannel(channel); err != nil {
			s.endIfCurrent(snap.userID, snap.id, snap.channelID)
			continue
		}
		if !resolved.Has(permissions.Speak) {
			s.setSpeakAllowed(snap.userID, snap.id, false)
		} else {
			s.setSpeakAllowed(snap.userID, snap.id, true)
		}
		s.setStreamAllowed(snap.userID, snap.id, resolved.Has(permissions.Stream))
		if !resolved.Has(permissions.Stream) && (snap.selfVideo || snap.selfStream) {
			s.clearStreamFlags(snap.userID, snap.id, snap.channelID)
		}
	}
}

// Run reconciles permissions until ctx is done.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.ReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Reconcile(ctx)
		}
	}
}

// Shutdown ends every live session and publishes a null state for each.
func (s *Service) Shutdown(_ context.Context) {
	s.mu.Lock()
	type ended struct {
		channelID string
		state     VoiceState
	}
	events := make([]ended, 0, len(s.sessions))
	for _, session := range s.sessions {
		events = append(events, ended{channelID: session.channelID, state: stateLocked(session, nil)})
		s.removeLocked(session)
	}
	s.connections = make(map[string]map[string]SignalSender)
	s.mu.Unlock()
	for _, event := range events {
		s.publishState(event.channelID, event.state)
	}
	if s.sfu != nil {
		s.sfu.close()
	}
}

// endSession removes a session whose signaling became unrecoverable.
func (s *Service) endSession(userID, sessionID string) {
	s.mu.Lock()
	session := s.sessions[userID]
	if session == nil || session.id != sessionID {
		s.mu.Unlock()
		return
	}
	channelID := session.channelID
	state := stateLocked(session, nil)
	s.removeLocked(session)
	s.mu.Unlock()
	s.publishState(channelID, state)
}

func (s *Service) publishSpeaking(channelID, userID string, speaking bool) {
	if s.cfg.Publisher == nil {
		return
	}
	data := Speaking{ChannelID: channelID, UserID: userID, Speaking: speaking}
	if err := s.cfg.Publisher.PublishChannel(channelID, EventVoiceSpeaking, data); err != nil {
		s.logger.Warn("voice speaking publish failed", "channel_id", channelID, "user_id", userID, "error", err)
	}
}

func (s *Service) resolve(ctx context.Context, userID string, isOwner bool, channelID string) (permissions.Set, error) {
	resolved, err := s.cfg.Authorizer.Resolve(ctx, userID, isOwner, channelID)
	if err != nil {
		return 0, domain.Internal(err)
	}
	return resolved, nil
}

func (s *Service) getChannel(ctx context.Context, channelID string) (store.Channel, error) {
	channel, err := s.cfg.Channels.GetChannel(ctx, channelID)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, domain.ErrNotFound) {
		return store.Channel{}, domain.ErrNotFound
	}
	if err != nil {
		var domainErr *domain.Error
		if errors.As(err, &domainErr) {
			return store.Channel{}, err
		}
		return store.Channel{}, domain.Internal(err)
	}
	return channel, nil
}

func (s *Service) publishState(channelID string, state VoiceState) {
	if s.cfg.Publisher == nil {
		return
	}
	if err := s.cfg.Publisher.PublishChannel(channelID, EventVoiceState, state); err != nil {
		s.logger.Warn("voice state publish failed", "channel_id", channelID, "user_id", state.UserID, "error", err)
	}
}

func (s *Service) removeLocked(session *voiceSession) {
	delete(s.sessions, session.userID)
	if room := s.channels[session.channelID]; room != nil {
		delete(room, session.userID)
		if len(room) == 0 {
			delete(s.channels, session.channelID)
		}
	}
	if s.sfu != nil {
		s.sfu.removeParticipant(session.userID, session.id)
	}
	if s.expired == nil {
		s.expired = make(map[string]time.Time)
	}
	now := s.now().UTC()
	for id, expires := range s.expired {
		if !now.Before(expires) {
			delete(s.expired, id)
		}
	}
	s.expired[session.id] = now.Add(expiredSessionTTL)
}

func (s *Service) endIfCurrent(userID, sessionID, channelID string) {
	s.mu.Lock()
	session := s.sessions[userID]
	if session == nil || session.id != sessionID {
		s.mu.Unlock()
		return
	}
	state := stateLocked(session, nil)
	s.removeLocked(session)
	s.mu.Unlock()
	s.publishState(channelID, state)
}

func (s *Service) setSpeakAllowed(userID, sessionID string, allowed bool) {
	s.mu.Lock()
	session := s.sessions[userID]
	if session != nil && session.id == sessionID {
		session.speakAllowed = allowed
		s.updateSFUFlagsLocked(session)
	}
	s.mu.Unlock()
}

func (s *Service) setStreamAllowed(userID, sessionID string, allowed bool) {
	s.mu.Lock()
	session := s.sessions[userID]
	if session != nil && session.id == sessionID {
		session.streamAllowed = allowed
		s.updateSFUFlagsLocked(session)
	}
	s.mu.Unlock()
}

func (s *Service) clearStreamFlags(userID, sessionID, channelID string) {
	s.mu.Lock()
	session := s.sessions[userID]
	if session == nil || session.id != sessionID {
		s.mu.Unlock()
		return
	}
	if !session.selfVideo && !session.selfStream {
		s.mu.Unlock()
		return
	}
	session.selfVideo = false
	session.selfStream = false
	state := stateLocked(session, &session.channelID)
	s.mu.Unlock()
	s.publishState(channelID, state)
}

func (s *Service) syncPermissionsLocked(session *voiceSession, resolved permissions.Set) {
	session.speakAllowed = resolved.Has(permissions.Speak)
	session.streamAllowed = resolved.Has(permissions.Stream)
	s.updateSFUFlagsLocked(session)
}

func (s *Service) updateSFUFlagsLocked(session *voiceSession) {
	if s.sfu == nil {
		return
	}
	s.sfu.updateFlags(session.userID, session.id, participantFlags{
		selfMute:      session.selfMute,
		selfDeaf:      session.selfDeaf,
		serverMute:    session.serverMute,
		serverDeaf:    session.serverDeaf,
		speakAllowed:  session.speakAllowed,
		streamAllowed: session.streamAllowed,
	})
}

func (s *Service) rebindSenderLocked(session *voiceSession) {
	if s.sfu == nil {
		return
	}
	s.sfu.setSender(session.userID, session.id, s.senderLocked(session.userID, session.familyID))
}

func (s *Service) sessionResponseLocked(session *voiceSession) Session {
	return Session{
		VoiceSessionID: session.id,
		ChannelID:      session.channelID,
		UserID:         session.userID,
		SelfMute:       session.selfMute,
		SelfDeaf:       session.selfDeaf,
		SelfVideo:      session.selfVideo,
		SelfStream:     session.selfStream,
		ServerMute:     session.serverMute,
		ServerDeaf:     session.serverDeaf,
		Polite:         true,
		ICEServers:     s.iceServersLocked(session),
		Media:          s.policy(),
		Participants:   s.rosterLocked(session.channelID),
	}
}

func (s *Service) rosterLocked(channelID string) []VoiceState {
	room := s.channels[channelID]
	participants := make([]VoiceState, 0, len(room))
	for _, session := range room {
		participants = append(participants, stateLocked(session, &session.channelID))
	}
	sort.Slice(participants, func(i, j int) bool {
		return participants[i].UserID < participants[j].UserID
	})
	return participants
}

func (s *Service) iceServersLocked(session *voiceSession) []ICEServer {
	servers := make([]ICEServer, 0, 2)
	if len(s.cfg.STUNURLs) > 0 {
		servers = append(servers, ICEServer{URLs: append([]string(nil), s.cfg.STUNURLs...)})
	}
	if len(s.cfg.TURNURLs) > 0 {
		expiry := s.now().UTC().Add(s.cfg.TURNCredentialTTL).Unix()
		username := fmt.Sprintf("%d:%s", expiry, session.userID)
		mac := hmac.New(sha1.New, []byte(s.cfg.TURNSecret))
		_, _ = mac.Write([]byte(username))
		credential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		servers = append(servers, ICEServer{
			URLs:       append([]string(nil), s.cfg.TURNURLs...),
			Username:   username,
			Credential: credential,
		})
	}
	return servers
}

func stateLocked(session *voiceSession, channelID *string) VoiceState {
	state := VoiceState{
		ChannelID:  channelID,
		UserID:     session.userID,
		SelfMute:   session.selfMute,
		SelfDeaf:   session.selfDeaf,
		ServerMute: session.serverMute,
		ServerDeaf: session.serverDeaf,
		SelfVideo:  session.selfVideo,
		SelfStream: session.selfStream,
	}
	if channelID != nil {
		state.VoiceSessionID = session.id
	}
	return state
}

func validateVoiceChannel(channel store.Channel) error {
	if channel.Type != "voice" && channel.Type != "video" {
		return domain.InvalidField("channel_id", "must reference a voice or video channel")
	}
	return nil
}

func unavailable(reason string) *domain.Error {
	return &domain.Error{
		Code:    "voice_unavailable",
		Status:  http.StatusServiceUnavailable,
		Message: "Voice is unavailable.",
		Details: map[string]any{"reason": reason},
	}
}
