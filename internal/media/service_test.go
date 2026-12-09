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
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	testUserA   = "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	testUserB   = "usr_01ARZ3NDEKTSV4RRFFQ69G5FAW"
	testUserC   = "usr_01ARZ3NDEKTSV4RRFFQ69G5FAX"
	testVoice1  = "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	testVoice2  = "chn_01ARZ3NDEKTSV4RRFFQ69G5FAW"
	testText    = "chn_01ARZ3NDEKTSV4RRFFQ69G5FAX"
	testVideo   = "chn_01ARZ3NDEKTSV4RRFFQ69G5FAY"
	testFamily1 = "fam_01ARZ3NDEKTSV4RRFFQ69G5FAV"
	testFamily2 = "fam_01ARZ3NDEKTSV4RRFFQ69G5FAW"
)

type fakeChannels struct {
	channels map[string]store.Channel
	err      error
}

func (f *fakeChannels) GetChannel(_ context.Context, channelID string) (store.Channel, error) {
	if f.err != nil {
		return store.Channel{}, f.err
	}
	channel, ok := f.channels[channelID]
	if !ok {
		return store.Channel{}, store.ErrNotFound
	}
	return channel, nil
}

type fakeAuthorizer struct {
	mu        sync.Mutex
	resolve   func(userID string, isOwner bool, channelID string) (permissions.Set, error)
	authority func(userID string, isOwner bool) (permissions.Authority, error)
}

func (f *fakeAuthorizer) Resolve(_ context.Context, userID string, isOwner bool, channelID string) (permissions.Set, error) {
	f.mu.Lock()
	fn := f.resolve
	f.mu.Unlock()
	if fn == nil {
		return permissions.All, nil
	}
	return fn(userID, isOwner, channelID)
}

func (f *fakeAuthorizer) Authority(_ context.Context, userID string, isOwner bool) (permissions.Authority, error) {
	f.mu.Lock()
	fn := f.authority
	f.mu.Unlock()
	if fn == nil {
		return permissions.Authority{IsOwner: isOwner, IsAdministrator: isOwner, HighestPosition: 10}, nil
	}
	return fn(userID, isOwner)
}

type publishedEvent struct {
	channelID string
	event     string
	data      any
}

type fakePublisher struct {
	mu     sync.Mutex
	events []publishedEvent
	err    error
	count  int
}

func (f *fakePublisher) PublishChannel(channelID, event string, data any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count++
	f.events = append(f.events, publishedEvent{channelID: channelID, event: event, data: data})
	return f.err
}

func (f *fakePublisher) snapshot() []publishedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]publishedEvent(nil), f.events...)
}

type testEnv struct {
	service   *Service
	channels  *fakeChannels
	auth      *fakeAuthorizer
	publisher *fakePublisher
}

func newTestEnv(t *testing.T, cfg Config) *testEnv {
	t.Helper()
	channels := &fakeChannels{channels: map[string]store.Channel{
		testVoice1: {ID: testVoice1, Type: "voice", Name: "Voice One"},
		testVoice2: {ID: testVoice2, Type: "voice", Name: "Voice Two"},
		testVideo:  {ID: testVideo, Type: "video", Name: "Video"},
		testText:   {ID: testText, Type: "text", Name: "Text"},
	}}
	auth := &fakeAuthorizer{}
	publisher := &fakePublisher{}
	cfg.Channels = channels
	cfg.Authorizer = auth
	cfg.Publisher = publisher
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Unix(1_800_000_000, 0).UTC() }
	}
	service, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &testEnv{service: service, channels: channels, auth: auth, publisher: publisher}
}

func defaultTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnv(t, DefaultConfig())
}

func TestJoinDefaultsAndRoster(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	session, created, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{})
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if !created {
		t.Fatal("created = false, want true")
	}
	if !session.Polite {
		t.Error("polite = false, want true")
	}
	if session.ChannelID != testVoice1 || session.UserID != testUserA {
		t.Errorf("session = %+v", session)
	}
	if len(session.Participants) != 1 || session.Participants[0].UserID != testUserA {
		t.Errorf("participants = %+v", session.Participants)
	}
	if session.Participants[0].ChannelID == nil || *session.Participants[0].ChannelID != testVoice1 {
		t.Errorf("participant channel = %v", session.Participants[0].ChannelID)
	}
	if session.Participants[0].VoiceSessionID != session.VoiceSessionID {
		t.Errorf("participant session = %q, want %q", session.Participants[0].VoiceSessionID, session.VoiceSessionID)
	}
	if len(session.ICEServers) != 0 {
		t.Errorf("ice servers = %+v", session.ICEServers)
	}
	if session.Media.MaxParticipants != defaultMaxParticipants {
		t.Errorf("max participants = %d", session.Media.MaxParticipants)
	}
	if len(session.Media.AudioCodecs) != 1 || session.Media.AudioCodecs[0] != "opus" {
		t.Errorf("audio codecs = %v", session.Media.AudioCodecs)
	}

	roster, err := env.service.Roster(ctx, testUserA, false, testVoice1)
	if err != nil {
		t.Fatalf("Roster: %v", err)
	}
	if roster.ChannelID != testVoice1 || len(roster.Participants) != 1 {
		t.Errorf("roster = %+v", roster)
	}

	events := env.publisher.snapshot()
	if len(events) != 1 || events[0].event != EventVoiceState || events[0].channelID != testVoice1 {
		t.Fatalf("events = %+v", events)
	}
	state, ok := events[0].data.(VoiceState)
	if !ok {
		t.Fatalf("event data type = %T", events[0].data)
	}
	if state.ChannelID == nil || *state.ChannelID != testVoice1 {
		t.Errorf("event channel = %v", state.ChannelID)
	}
}

func TestJoinPermissionChecks(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.SendMessages, nil
	}
	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing VIEW_CHANNEL error = %v, want not_found", err)
	}

	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel, nil
	}
	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("missing CONNECT error = %v, want forbidden", err)
	}

	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel | permissions.Connect, nil
	}
	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{SelfVideo: true}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("missing STREAM error = %v, want forbidden", err)
	}
}

func TestJoinChannelTypeAndDisabled(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testText, JoinRequest{}); err == nil {
		t.Fatal("text channel join succeeded")
	} else {
		var domainErr *domain.Error
		if !errors.As(err, &domainErr) || domainErr.Status != 400 {
			t.Fatalf("text channel error = %v", err)
		}
	}

	cfg := DefaultConfig()
	cfg.Enabled = false
	disabled := newTestEnv(t, cfg)
	if _, _, err := disabled.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err == nil {
		t.Fatal("disabled join succeeded")
	} else {
		var domainErr *domain.Error
		if !errors.As(err, &domainErr) || domainErr.Code != "voice_unavailable" ||
			domainErr.Details.(map[string]any)["reason"] != "disabled" {
			t.Fatalf("disabled error = %#v", domainErr)
		}
	}
}

func TestJoinCapacityAndMoveKeepsOldSession(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxParticipants = 2
	env := newTestEnv(t, cfg)
	ctx := context.Background()

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join A: %v", err)
	}
	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("rejoin A: %v", err)
	}
	if _, _, err := env.service.Join(ctx, testUserB, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join B: %v", err)
	}
	// Moving from a different channel into a full channel must not end the old
	// session.
	if _, _, err := env.service.Join(ctx, testUserC, false, testFamily1, testVoice2, JoinRequest{}); err != nil {
		t.Fatalf("join C: %v", err)
	}
	_, _, err := env.service.Join(ctx, testUserC, false, testFamily1, testVoice1, JoinRequest{})
	var domainErr *domain.Error
	if !errors.As(err, &domainErr) || domainErr.Code != "voice_unavailable" ||
		domainErr.Details.(map[string]any)["reason"] != "capacity" {
		t.Fatalf("capacity error = %v", err)
	}
	roster, err := env.service.Roster(ctx, testUserC, false, testVoice2)
	if err != nil {
		t.Fatalf("roster: %v", err)
	}
	if len(roster.Participants) != 1 {
		t.Fatalf("C was evicted from the old channel: %+v", roster.Participants)
	}
}

func TestRejoinSameChannelIsIdempotent(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	first, created, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{SelfMute: true})
	if err != nil || !created {
		t.Fatalf("first join: %v created=%v", err, created)
	}
	second, created, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{SelfMute: true})
	if err != nil {
		t.Fatalf("second join: %v", err)
	}
	if created {
		t.Fatal("second join created a new session")
	}
	if second.VoiceSessionID != first.VoiceSessionID {
		t.Errorf("session id changed: %q -> %q", first.VoiceSessionID, second.VoiceSessionID)
	}
	if got := len(env.publisher.snapshot()); got != 1 {
		t.Errorf("events = %d, want 1", got)
	}

	third, created, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{SelfMute: false})
	if err != nil {
		t.Fatalf("flag-changing rejoin: %v", err)
	}
	if created {
		t.Fatal("flag-changing rejoin created a new session")
	}
	if third.VoiceSessionID != first.VoiceSessionID {
		t.Errorf("session id changed on update: %q -> %q", first.VoiceSessionID, third.VoiceSessionID)
	}
	if third.SelfMute {
		t.Error("self_mute not applied")
	}
	if got := len(env.publisher.snapshot()); got != 2 {
		t.Errorf("events = %d, want 2", got)
	}
}

func TestMoveEndsOldSessionAndPublishesNull(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	first, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{})
	if err != nil {
		t.Fatalf("join one: %v", err)
	}
	second, created, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice2, JoinRequest{})
	if err != nil {
		t.Fatalf("join two: %v", err)
	}
	if !created || second.VoiceSessionID == first.VoiceSessionID {
		t.Fatalf("move did not create a new session: created=%v first=%q second=%q", created, first.VoiceSessionID, second.VoiceSessionID)
	}

	events := env.publisher.snapshot()
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	if events[1].channelID != testVoice1 || events[2].channelID != testVoice2 {
		t.Errorf("event channels = %q, %q", events[1].channelID, events[2].channelID)
	}
	left := events[1].data.(VoiceState)
	if left.ChannelID != nil || left.VoiceSessionID != "" {
		t.Errorf("old state = %+v", left)
	}
	oldRoster, err := env.service.Roster(ctx, testUserA, false, testVoice1)
	if err != nil {
		t.Fatalf("old roster: %v", err)
	}
	if len(oldRoster.Participants) != 0 {
		t.Errorf("old roster = %+v", oldRoster.Participants)
	}
	newRoster, err := env.service.Roster(ctx, testUserA, false, testVoice2)
	if err != nil {
		t.Fatalf("new roster: %v", err)
	}
	if len(newRoster.Participants) != 1 {
		t.Errorf("new roster = %+v", newRoster.Participants)
	}
}

func TestLeaveIsIdempotent(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}
	left, err := env.service.Leave(ctx, testUserA, false, testVoice1)
	if err != nil || !left {
		t.Fatalf("leave: %v left=%v", err, left)
	}
	events := env.publisher.snapshot()
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	state := events[1].data.(VoiceState)
	if state.ChannelID != nil {
		t.Errorf("leave channel = %v, want null", state.ChannelID)
	}

	left, err = env.service.Leave(ctx, testUserA, false, testVoice1)
	if err != nil || left {
		t.Fatalf("second leave: %v left=%v", err, left)
	}
	if got := len(env.publisher.snapshot()); got != 2 {
		t.Errorf("events after idempotent leave = %d, want 2", got)
	}
}

func TestUpdateRequiresSessionAndStream(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()
	muted := true
	video := true

	if _, err := env.service.Update(ctx, testUserA, false, testVoice1, UpdateRequest{SelfMute: &muted}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("update without session error = %v, want conflict", err)
	}
	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}
	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel | permissions.Connect, nil
	}
	if _, err := env.service.Update(ctx, testUserA, false, testVoice1, UpdateRequest{SelfVideo: &video}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("video without stream error = %v, want forbidden", err)
	}
	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.All, nil
	}
	session, err := env.service.Update(ctx, testUserA, false, testVoice1, UpdateRequest{SelfMute: &muted})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !session.SelfMute {
		t.Error("self_mute not applied")
	}
	events := env.publisher.snapshot()
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
}

func TestModerationPermissionsAndHierarchy(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()
	muted := true

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join target: %v", err)
	}

	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel, nil
	}
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserA, ModerationRequest{ServerMute: &muted}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("moderation without bit = %v", err)
	}

	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel | permissions.MuteMembers, nil
	}
	env.auth.authority = func(userID string, _ bool) (permissions.Authority, error) {
		if userID == testUserB {
			return permissions.Authority{HighestPosition: 5}, nil
		}
		return permissions.Authority{HighestPosition: 10}, nil
	}
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserA, ModerationRequest{ServerMute: &muted}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("lower moderator = %v", err)
	}

	env.auth.authority = func(userID string, _ bool) (permissions.Authority, error) {
		if userID == testUserB {
			return permissions.Authority{HighestPosition: 20}, nil
		}
		return permissions.Authority{HighestPosition: 10}, nil
	}
	state, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserA, ModerationRequest{ServerMute: &muted})
	if err != nil {
		t.Fatalf("moderate: %v", err)
	}
	if !state.ServerMute || state.ChannelID == nil || *state.ChannelID != testVoice1 {
		t.Errorf("state = %+v", state)
	}
	if got := len(env.publisher.snapshot()); got != 2 {
		t.Errorf("events = %d, want 2", got)
	}

	env.auth.authority = func(string, bool) (permissions.Authority, error) {
		return permissions.Authority{HighestPosition: 1}, nil
	}
	if _, err := env.service.Moderate(ctx, testUserB, true, testVoice1, testUserA, ModerationRequest{ServerMute: &muted}); err != nil {
		t.Fatalf("owner bypass: %v", err)
	}
}

func TestModerationTargetMustBeInChannel(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()
	muted := true

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice2, JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}
	if _, err := env.service.Moderate(ctx, testUserB, false, testVoice1, testUserA, ModerationRequest{ServerMute: &muted}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("moderation in wrong channel = %v", err)
	}
}

func TestDisconnectFamilyEndsBoundSessionOnly(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}
	env.service.DisconnectFamily(ctx, testUserA, testFamily2)
	if got := len(env.publisher.snapshot()); got != 1 {
		t.Fatalf("wrong family ended the session")
	}
	env.service.DisconnectFamily(ctx, testUserA, testFamily1)
	events := env.publisher.snapshot()
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	if events[1].data.(VoiceState).ChannelID != nil {
		t.Error("disconnect state did not clear channel")
	}
}

func TestReconcileEndsOnLostConnectAndClearsStream(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{SelfVideo: true, SelfStream: true}); err != nil {
		t.Fatalf("join: %v", err)
	}
	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel | permissions.Connect, nil
	}
	env.service.Reconcile(ctx)
	events := env.publisher.snapshot()
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	state := events[1].data.(VoiceState)
	if state.SelfVideo || state.SelfStream {
		t.Errorf("stream flags not cleared: %+v", state)
	}

	env.auth.resolve = func(string, bool, string) (permissions.Set, error) {
		return permissions.ViewChannel, nil
	}
	env.service.Reconcile(ctx)
	events = env.publisher.snapshot()
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	if events[2].data.(VoiceState).ChannelID != nil {
		t.Error("reconcile leave did not clear channel")
	}
	roster, err := env.service.Roster(ctx, testUserA, false, testVoice1)
	if err != nil {
		t.Fatalf("roster: %v", err)
	}
	if len(roster.Participants) != 0 {
		t.Fatalf("roster = %+v", roster.Participants)
	}
}

func TestTURNCredentialsStayOutOfEvents(t *testing.T) {
	cfg := DefaultConfig()
	cfg.STUNURLs = []string{"stun:stun.example.test:3478"}
	cfg.TURNURLs = []string{"turns:turn.example.test:5349"}
	cfg.TURNSecret = "test-only-turn-secret-value"
	env := newTestEnv(t, cfg)
	ctx := context.Background()

	session, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{})
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	if len(session.ICEServers) != 2 {
		t.Fatalf("ice servers = %+v", session.ICEServers)
	}
	turn := session.ICEServers[1]
	if turn.Username == "" || turn.Credential == "" {
		t.Fatalf("turn server missing credentials: %+v", turn)
	}

	roster, err := env.service.Roster(ctx, testUserA, false, testVoice1)
	if err != nil {
		t.Fatalf("roster: %v", err)
	}
	rosterJSON, err := json.Marshal(roster)
	if err != nil {
		t.Fatalf("marshal roster: %v", err)
	}
	if strings.Contains(string(rosterJSON), turn.Credential) || strings.Contains(string(rosterJSON), "test-only-turn-secret") {
		t.Fatalf("roster leaked TURN credentials: %s", rosterJSON)
	}

	eventJSON, err := json.Marshal(env.publisher.snapshot()[0].data)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if strings.Contains(string(eventJSON), turn.Credential) || strings.Contains(string(eventJSON), turn.Username) {
		t.Fatalf("event leaked TURN credentials: %s", eventJSON)
	}
}

func TestPublishFailureDoesNotFailMutation(t *testing.T) {
	env := defaultTestEnv(t)
	env.publisher.err = errors.New("hub closed")
	ctx := context.Background()

	if _, created, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil || !created {
		t.Fatalf("join: %v created=%v", err, created)
	}
	if _, err := env.service.Leave(ctx, testUserA, false, testVoice1); err != nil {
		t.Fatalf("leave: %v", err)
	}
}

func TestShutdownEndsEverySession(t *testing.T) {
	env := defaultTestEnv(t)
	ctx := context.Background()

	if _, _, err := env.service.Join(ctx, testUserA, false, testFamily1, testVoice1, JoinRequest{}); err != nil {
		t.Fatalf("join A: %v", err)
	}
	if _, _, err := env.service.Join(ctx, testUserB, false, testFamily1, testVoice2, JoinRequest{}); err != nil {
		t.Fatalf("join B: %v", err)
	}
	env.service.Shutdown(ctx)
	events := env.publisher.snapshot()
	if len(events) != 4 {
		t.Fatalf("events = %d, want 4", len(events))
	}
	for _, event := range events[2:] {
		if event.data.(VoiceState).ChannelID != nil {
			t.Errorf("shutdown event did not clear channel: %+v", event)
		}
	}
}

func TestNewValidatesConfig(t *testing.T) {
	base := DefaultConfig()
	base.Channels = &fakeChannels{channels: map[string]store.Channel{}}
	base.Authorizer = &fakeAuthorizer{}

	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "max participants", mutate: func(c *Config) { c.MaxParticipants = 1 }},
		{name: "opus channels", mutate: func(c *Config) { c.Opus.Channels = 3 }},
		{name: "opus frame", mutate: func(c *Config) { c.Opus.FrameDurationMS = 25 }},
		{name: "opus bitrate", mutate: func(c *Config) { c.Opus.MaxBitrateBPS = 1000 }},
		{name: "stun url", mutate: func(c *Config) { c.STUNURLs = []string{"http://example.test"} }},
		{name: "turn secret", mutate: func(c *Config) { c.TURNURLs = []string{"turn:turn.example.test:3478"} }},
		{name: "turn url", mutate: func(c *Config) {
			c.TURNURLs = []string{"stun:turn.example.test:3478"}
			c.TURNSecret = "a-very-long-turn-secret"
		}},
		{name: "public ip", mutate: func(c *Config) { c.PublicIP = "not-an-ip" }},
		{name: "ports", mutate: func(c *Config) { c.UDPPortMin = 5000 }},
		{name: "port order", mutate: func(c *Config) { c.UDPPortMin = 6000; c.UDPPortMax = 5000 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			tt.mutate(&cfg)
			if _, err := New(cfg); err == nil {
				t.Fatal("New accepted an invalid configuration")
			}
		})
	}
}

func TestPolicyAdvertisesVideoCodecs(t *testing.T) {
	ctx := context.Background()

	enabled := defaultTestEnv(t)
	if !enabled.service.VideoEnabled() {
		t.Fatal("VideoEnabled = false, want true by default")
	}
	session, _, err := enabled.service.Join(ctx, testUserA, false, testFamily1, testVideo, JoinRequest{})
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	want := []string{"vp8", "vp9"}
	if len(session.Media.VideoCodecs) != len(want) {
		t.Fatalf("video_codecs = %v, want %v", session.Media.VideoCodecs, want)
	}
	for i, codec := range want {
		if session.Media.VideoCodecs[i] != codec {
			t.Fatalf("video_codecs = %v, want %v", session.Media.VideoCodecs, want)
		}
	}

	videoOff := DefaultConfig()
	videoOff.VideoEnabled = false
	offEnv := newTestEnv(t, videoOff)
	if offEnv.service.VideoEnabled() {
		t.Fatal("VideoEnabled = true with video disabled")
	}
	if codecs := offEnv.service.Policy().VideoCodecs; len(codecs) != 0 {
		t.Fatalf("video_codecs = %v with video disabled, want empty", codecs)
	}
	if codecs := offEnv.service.Policy().VideoCodecs; codecs == nil {
		t.Fatal("video_codecs is nil, want an empty array")
	}

	mediaOff := DefaultConfig()
	mediaOff.Enabled = false
	offEnv = newTestEnv(t, mediaOff)
	if offEnv.service.VideoEnabled() {
		t.Fatal("VideoEnabled = true with media disabled")
	}
	if codecs := offEnv.service.Policy().VideoCodecs; codecs == nil || len(codecs) != 0 {
		t.Fatalf("video_codecs = %#v with media disabled, want empty", codecs)
	}
}
