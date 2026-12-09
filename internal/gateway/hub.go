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

// Package gateway implements the v1 WebSocket lifecycle, sessions, sequence
// numbers, resume replay, heartbeats, and presence.
package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/huginn/huginn-nest/internal/auth"
)

const defaultResumeHistory = 1024

var (
	versionPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
	// ErrClosed is returned by Publish after Shutdown.
	ErrClosed = errors.New("gateway: hub is shut down")
)

// Authenticator validates gateway tokens and live session state.
type Authenticator interface {
	Authenticate(ctx context.Context, authorization, requestID string) (auth.Principal, error)
	CheckSession(ctx context.Context, userID, familyID string) (auth.Principal, error)
}

// ChannelAuthorizer filters channel-scoped dispatches. Implementations must
// resolve the user's current VIEW_CHANNEL permission.
type ChannelAuthorizer interface {
	CanViewChannel(ctx context.Context, userID string, isOwner bool, channelID string) (bool, error)
	ViewableChannels(ctx context.Context, userID string, isOwner bool) (map[string]struct{}, error)
}

// Config configures the gateway hub.
type Config struct {
	Version                 string
	HeartbeatInterval       time.Duration
	HeartbeatTimeout        time.Duration
	IdentifyTimeout         time.Duration
	ResumeWindow            time.Duration
	MaxPayloadBytes         int64
	ResumeHistory           int
	ConnectionRatePerMinute int
	Auth                    Authenticator
	ChannelAuthorizer       ChannelAuthorizer
	// Voice bridges VOICE_SIGNAL to the media subsystem. Nil disables voice
	// signaling; the gateway keeps closing VOICE_SIGNAL with 4000.
	Voice Voice
	// MemberLoader returns the REST Member representation sent as the joining
	// member's own member.add after READY. Nil disables the self event.
	MemberLoader func(ctx context.Context, userID string) (any, error)
	Logger       *slog.Logger
	Now          func() time.Time
}

// Event is one buffered dispatch event for a user stream.
type Event struct {
	Seq       uint64
	Name      string
	Data      json.RawMessage
	ChannelID string
	At        time.Time
}

type userStream struct {
	seq      uint64
	events   []Event
	sessions map[*Session]struct{}
	online   bool
	isOwner  bool
}

type resumeRecord struct {
	UserID  string
	LastAck uint64
	Expires time.Time
	ConnID  string
}

type connectionWindow struct {
	count int
	reset time.Time
}

type connectionLimiter struct {
	mu      sync.Mutex
	windows map[string]connectionWindow
}

// Hub owns gateway sessions, per-user sequences, presence, and resume state.
type Hub struct {
	cfg    Config
	logger *slog.Logger
	auth   Authenticator
	now    func() time.Time

	mu       sync.Mutex
	sessions map[string]*Session
	users    map[string]*userStream
	resume   map[[32]byte]*resumeRecord
	closed   bool
	wg       sync.WaitGroup

	connections *connectionLimiter
}

// New builds a gateway hub.
func New(cfg Config) (*Hub, error) {
	if !versionPattern.MatchString(cfg.Version) {
		return nil, errors.New("gateway: version must be a positive integer string")
	}
	if cfg.Auth == nil {
		return nil, errors.New("gateway: authenticator is required")
	}
	if cfg.HeartbeatInterval < time.Second {
		return nil, errors.New("gateway: heartbeat interval must be at least 1s")
	}
	if cfg.HeartbeatTimeout < time.Second {
		return nil, errors.New("gateway: heartbeat timeout must be at least 1s")
	}
	if cfg.HeartbeatTimeout > cfg.HeartbeatInterval {
		return nil, errors.New("gateway: heartbeat timeout must not exceed the interval")
	}
	if cfg.IdentifyTimeout <= 0 {
		return nil, errors.New("gateway: identify timeout must be positive")
	}
	if cfg.ResumeWindow < 5*time.Minute {
		return nil, errors.New("gateway: resume window must be at least 5m")
	}
	if cfg.MaxPayloadBytes < 1024 {
		return nil, errors.New("gateway: max payload must be at least 1024 bytes")
	}
	if cfg.ConnectionRatePerMinute < 0 {
		return nil, errors.New("gateway: connection rate limit must not be negative")
	}
	if cfg.ResumeHistory <= 0 {
		cfg.ResumeHistory = defaultResumeHistory
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Hub{
		cfg:         cfg,
		logger:      cfg.Logger,
		auth:        cfg.Auth,
		now:         cfg.Now,
		sessions:    make(map[string]*Session),
		users:       make(map[string]*userStream),
		resume:      make(map[[32]byte]*resumeRecord),
		connections: &connectionLimiter{windows: make(map[string]connectionWindow)},
	}, nil
}

// Publish sends a nest-scoped event to every user stream. Users who have never
// connected have no stream and receive no buffered event; they refetch state on
// first READY.
func (h *Hub) Publish(event string, data any) error {
	if !eventNamePattern.MatchString(event) {
		return fmt.Errorf("gateway: invalid event name %q", event)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("gateway: marshal %s: %w", event, err)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	for _, stream := range h.users {
		h.appendEventLocked(stream, event, raw, "")
	}
	return nil
}

// PublishChannel sends a channel-scoped event only to user streams that
// currently hold VIEW_CHANNEL. The check runs outside the hub lock; a failed
// check denies delivery. Events are stored with their channel ID so replay can
// re-check the resuming member's current visibility.
func (h *Hub) PublishChannel(channelID, event string, data any) error {
	if channelID == "" {
		return errors.New("gateway: channel id is required")
	}
	if !eventNamePattern.MatchString(event) {
		return fmt.Errorf("gateway: invalid event name %q", event)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("gateway: marshal %s: %w", event, err)
	}

	type target struct {
		userID  string
		isOwner bool
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ErrClosed
	}
	targets := make([]target, 0, len(h.users))
	for userID, stream := range h.users {
		targets = append(targets, target{userID: userID, isOwner: stream.isOwner})
	}
	authorizer := h.cfg.ChannelAuthorizer
	h.mu.Unlock()

	allowed := make([]string, 0, len(targets))
	if authorizer == nil {
		for _, candidate := range targets {
			allowed = append(allowed, candidate.userID)
		}
	} else {
		for _, candidate := range targets {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			ok, err := authorizer.CanViewChannel(ctx, candidate.userID, candidate.isOwner, channelID)
			cancel()
			if err != nil {
				h.logger.Warn("channel audience check failed",
					"user_id", candidate.userID,
					"channel_id", channelID,
					"error", err,
				)
				continue
			}
			if ok {
				allowed = append(allowed, candidate.userID)
			}
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	for _, userID := range allowed {
		if stream := h.users[userID]; stream != nil {
			h.appendEventLocked(stream, event, raw, channelID)
		}
	}
	return nil
}

// PublishToUser sends a nest-scoped event to one user's stream.
func (h *Hub) PublishToUser(userID, event string, data any) error {
	if !eventNamePattern.MatchString(event) {
		return fmt.Errorf("gateway: invalid event name %q", event)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("gateway: marshal %s: %w", event, err)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	h.publishToUserLocked(userID, event, raw)
	return nil
}

// Stats is a point-in-time gateway snapshot for metrics.
type Stats struct {
	Sessions int
	Online   int
}

// Stats returns session and online-user counts.
func (h *Hub) Stats() Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	online := 0
	for _, stream := range h.users {
		if stream.online {
			online++
		}
	}
	return Stats{Sessions: len(h.sessions), Online: online}
}

// CurrentSeq returns the latest sequence for a user stream.
func (h *Hub) CurrentSeq(userID string) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if stream := h.users[userID]; stream != nil {
		return stream.seq
	}
	return 0
}

// AllowConnection reports whether a new handshake from source is under the
// per-minute connection limit. A non-positive limit disables the check.
func (h *Hub) AllowConnection(source string) (bool, int) {
	limit := h.cfg.ConnectionRatePerMinute
	if limit <= 0 {
		return true, 0
	}
	now := time.Now().UTC()
	limiter := h.connections
	limiter.mu.Lock()
	defer limiter.mu.Unlock()

	if len(limiter.windows) > 10000 {
		for candidate, window := range limiter.windows {
			if !now.Before(window.reset) {
				delete(limiter.windows, candidate)
			}
		}
	}
	window, ok := limiter.windows[source]
	if !ok || !now.Before(window.reset) {
		window = connectionWindow{reset: now.Add(time.Minute)}
	}
	if window.count >= limit {
		retry := int(window.reset.Sub(now).Seconds())
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	window.count++
	limiter.windows[source] = window
	return true, 0
}

// Shutdown closes every session with 4011 and waits for handlers to finish.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
	}
	sessions := make([]*Session, 0, len(h.sessions))
	for _, session := range h.sessions {
		sessions = append(sessions, session)
	}
	h.mu.Unlock()

	for _, session := range sessions {
		session.Close(closeShuttingDown, "gateway shutting down")
	}

	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Hub) register(session *Session) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.sessions[session.ID] = session
	return true
}

func (h *Hub) remove(session *Session) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.sessions, session.ID)
	if session.userID == "" {
		return
	}

	if session.resumeSet {
		if record := h.resume[session.resumeHash]; record != nil && record.ConnID == session.ID {
			record.LastAck = session.ackSeq
		}
	}

	stream := h.users[session.userID]
	if stream == nil {
		return
	}
	delete(stream.sessions, session)
	if len(stream.sessions) == 0 && stream.online {
		stream.online = false
		if !h.closed {
			data, err := marshalPresence(session.userID, statusOffline)
			if err == nil {
				h.publishAllLocked(eventPresenceUpdate, data)
			}
		}
	}
}

// attach authenticates a session into a user stream, sends READY (and replay),
// and updates presence. It returns false when the session must close. viewable
// is the user's current channel-visibility snapshot for replay; nil disables
// channel filtering (authorizer not configured).
func (h *Hub) attach(session *Session, principal auth.Principal, resumeToken string, selfMember json.RawMessage, viewable map[string]struct{}) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		session.Close(closeShuttingDown, "gateway shutting down")
		return false
	}
	now := h.now().UTC().Truncate(time.Millisecond)
	h.cleanupLocked(now)

	userID := principal.User.ID
	stream := h.users[userID]
	if stream == nil {
		stream = &userStream{
			events:   make([]Event, 0, h.cfg.ResumeHistory),
			sessions: make(map[*Session]struct{}),
		}
		h.users[userID] = stream
	}
	stream.isOwner = principal.User.IsOwner

	resumed := false
	var lastAck uint64
	if resumeToken != "" {
		key := sha256.Sum256([]byte(resumeToken))
		record := h.resume[key]
		if record != nil {
			delete(h.resume, key)
		}
		if record != nil && record.UserID == userID && now.Before(record.Expires) &&
			h.canReplayLocked(stream, record.LastAck) {
			resumed = true
			lastAck = record.LastAck
		}
	}

	token, err := h.issueResumeTokenLocked(session, userID, lastAck, now)
	if err != nil {
		h.logger.Error("resume token generation failed", "error", err)
		session.Close(closeInternal, "internal error")
		return false
	}

	session.userID = userID
	session.familyID = principal.FamilyID
	session.ackSeq = lastAck
	session.resumeSet = true

	ready, err := json.Marshal(readyPayload{
		Op: opReady,
		D: readyData{
			GatewayVersion:      h.cfg.Version,
			SessionID:           session.ID,
			Resumed:             resumed,
			ResumeToken:         token,
			ResumeExpiresAt:     protocolTimestamp(now.Add(h.cfg.ResumeWindow)),
			HeartbeatIntervalMS: h.cfg.HeartbeatInterval.Milliseconds(),
			HeartbeatTimeoutMS:  h.cfg.HeartbeatTimeout.Milliseconds(),
			LastSeq:             stream.seq,
			User: userSummary{
				ID:          principal.User.ID,
				DisplayName: principal.User.DisplayName,
				AvatarURL:   principal.User.AvatarURL,
				CreatedAt:   protocolTimestamp(principal.User.CreatedAt),
			},
		},
	})
	if err != nil {
		h.logger.Error("READY marshal failed", "error", err)
		session.Close(closeInternal, "internal error")
		return false
	}
	if !session.enqueue(ready) {
		return false
	}

	if resumed {
		for _, event := range stream.events {
			if event.Seq <= lastAck {
				continue
			}
			if event.ChannelID != "" && viewable != nil {
				if _, ok := viewable[event.ChannelID]; !ok {
					continue
				}
			}
			message, err := json.Marshal(dispatchMessage(event.Seq, event.Name, event.Data))
			if err != nil {
				h.logger.Error("replay marshal failed", "event", event.Name, "error", err)
				session.Close(closeInternal, "internal error")
				return false
			}
			if !session.enqueue(message) {
				return false
			}
		}
	}

	wasOnline := stream.online
	stream.sessions[session] = struct{}{}
	stream.online = true

	// The joining member receives their own member.add after READY. Resumed
	// sessions already have the event in their replay stream, if it is still
	// buffered.
	if !resumed && len(selfMember) > 0 {
		h.appendEventLocked(stream, eventMemberAdd, selfMember, "")
	}

	if !wasOnline {
		if data, err := marshalPresence(userID, statusOnline); err == nil {
			h.publishAllLocked(eventPresenceUpdate, data)
		}
	}
	for otherID, other := range h.users {
		if otherID == userID || !other.online {
			continue
		}
		if data, err := marshalPresence(otherID, statusOnline); err == nil {
			h.publishToUserLocked(userID, eventPresenceUpdate, data)
		}
	}
	return true
}

func (h *Hub) issueResumeTokenLocked(session *Session, userID string, lastAck uint64, now time.Time) (string, error) {
	if session.resumeSet {
		delete(h.resume, session.resumeHash)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	key := sha256.Sum256([]byte(token))
	h.resume[key] = &resumeRecord{
		UserID:  userID,
		LastAck: lastAck,
		Expires: now.Add(h.cfg.ResumeWindow),
		ConnID:  session.ID,
	}
	session.resumeHash = key
	return token, nil
}

func (h *Hub) cleanupLocked(now time.Time) {
	for key, record := range h.resume {
		if !now.Before(record.Expires) {
			delete(h.resume, key)
		}
	}
}

func (h *Hub) loadSelfMember(userID string) json.RawMessage {
	if h.cfg.MemberLoader == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	member, err := h.cfg.MemberLoader(ctx, userID)
	if err != nil {
		h.logger.Warn("self member load failed", "user_id", userID, "error", err)
		return nil
	}
	raw, err := json.Marshal(member)
	if err != nil {
		h.logger.Warn("self member marshal failed", "user_id", userID, "error", err)
		return nil
	}
	return raw
}

func (h *Hub) loadViewableChannels(principal auth.Principal) (map[string]struct{}, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return h.cfg.ChannelAuthorizer.ViewableChannels(ctx, principal.User.ID, principal.User.IsOwner)
}

func (h *Hub) canReplayLocked(stream *userStream, lastAck uint64) bool {
	if lastAck > stream.seq {
		return false
	}
	if lastAck == stream.seq {
		return true
	}
	if len(stream.events) == 0 {
		return false
	}
	return stream.events[0].Seq <= lastAck+1
}

func (h *Hub) publishAllLocked(event string, data json.RawMessage) {
	for _, stream := range h.users {
		h.appendEventLocked(stream, event, data, "")
	}
}

func (h *Hub) publishToUserLocked(userID, event string, data json.RawMessage) {
	if stream := h.users[userID]; stream != nil {
		h.appendEventLocked(stream, event, data, "")
	}
}

func (h *Hub) appendEventLocked(stream *userStream, event string, data json.RawMessage, channelID string) {
	now := h.now().UTC().Truncate(time.Millisecond)
	stream.seq++
	stream.events = append(stream.events, Event{
		Seq:       stream.seq,
		Name:      event,
		Data:      data,
		ChannelID: channelID,
		At:        now,
	})

	cutoff := now.Add(-h.cfg.ResumeWindow)
	drop := 0
	for drop < len(stream.events) {
		oldest := stream.events[drop]
		if len(stream.events)-drop <= h.cfg.ResumeHistory && !oldest.At.Before(cutoff) {
			break
		}
		drop++
	}
	if drop > 0 {
		stream.events = append([]Event(nil), stream.events[drop:]...)
	}

	message, err := json.Marshal(dispatchMessage(stream.seq, event, data))
	if err != nil {
		h.logger.Error("dispatch marshal failed", "event", event, "error", err)
		return
	}
	for session := range stream.sessions {
		_ = session.enqueue(message)
	}
}

func (h *Hub) acceptHeartbeat(session *Session, ack uint64, now time.Time) (ok bool, limited bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session.lastClientHeartbeat != (time.Time{}) &&
		now.Sub(session.lastClientHeartbeat) < time.Second {
		return false, true
	}
	session.lastClientHeartbeat = now
	if stream := h.users[session.userID]; stream != nil && ack > stream.seq {
		ack = stream.seq
	}
	if ack > session.ackSeq {
		session.ackSeq = ack
	}
	select {
	case session.ackNotify <- struct{}{}:
	default:
	}
	return true, false
}
