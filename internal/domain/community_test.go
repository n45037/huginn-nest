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

package domain

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/migrations"
)

var domainTestNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func newTestCommunity(t *testing.T) (*Community, *store.Store) {
	t.Helper()
	ctx := context.Background()

	st, err := store.Open(ctx, store.Options{
		Path:        filepath.Join(t.TempDir(), "nest.db"),
		BusyTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close store: %v", err)
		}
	})
	if _, err := st.Migrate(ctx, migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return NewCommunity(st, func() time.Time { return domainTestNow }), st
}

func wantDomainCode(t *testing.T, err error, code string) {
	t.Helper()
	var target *Error
	if !errors.As(err, &target) {
		t.Fatalf("error = %T %v, want *domain.Error", err, err)
	}
	if target.Code != code {
		t.Fatalf("error code = %q, want %q (%v)", target.Code, code, err)
	}
}

func TestCreateAndUpdateRoom(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	first, err := community.CreateRoom(ctx, CreateRoomInput{Name: "  General  "})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if first.Name != "General" || first.Position != 0 {
		t.Fatalf("room = %+v", first)
	}
	second, err := community.CreateRoom(ctx, CreateRoomInput{Name: "Second"})
	if err != nil {
		t.Fatalf("CreateRoom second: %v", err)
	}
	if second.Position != 1 {
		t.Fatalf("append position = %d, want 1", second.Position)
	}

	position := 10
	name := "Renamed"
	updated, err := community.UpdateRoom(ctx, first.ID, UpdateRoomInput{Name: &name, Position: &position})
	if err != nil {
		t.Fatalf("UpdateRoom: %v", err)
	}
	if updated.Name != name || updated.Position != position {
		t.Fatalf("updated = %+v", updated)
	}

	if err := community.DeleteRoom(ctx, second.ID); err != nil {
		t.Fatalf("DeleteRoom: %v", err)
	}
	if _, err := community.GetRoom(ctx, second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRoom after delete = %v", err)
	}
}

func TestRoomValidation(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	tests := []struct {
		name  string
		input CreateRoomInput
	}{
		{name: "empty name", input: CreateRoomInput{Name: "  "}},
		{name: "long name", input: CreateRoomInput{Name: strings.Repeat("x", 101)}},
		{name: "negative position", input: CreateRoomInput{Name: "Bad", Position: intPtr(-1)}},
		{name: "large position", input: CreateRoomInput{Name: "Bad", Position: intPtr(1001)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := community.CreateRoom(ctx, tt.input)
			wantDomainCode(t, err, "invalid_request")
		})
	}

	room, err := community.CreateRoom(ctx, CreateRoomInput{Name: "Okay"})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if _, err := community.UpdateRoom(ctx, room.ID, UpdateRoomInput{}); err == nil {
		t.Fatal("empty update was accepted")
	}
	if _, err := community.GetRoom(ctx, "not-a-room"); err == nil {
		t.Fatal("invalid room id was accepted")
	}
}

func TestDeleteRoomWithChannelsConflicts(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	room, err := community.CreateRoom(ctx, CreateRoomInput{Name: "General"})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if _, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: room.ID,
		Type:   "text",
		Name:   "general",
	}); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	err = community.DeleteRoom(ctx, room.ID)
	wantDomainCode(t, err, "conflict")
}

func TestCreateChannelTypesAndDefaults(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	room, err := community.CreateRoom(ctx, CreateRoomInput{Name: "General"})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	topic := "Say hello."
	text, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: room.ID,
		Type:   "text",
		Name:   " general ",
		Topic:  &topic,
	})
	if err != nil {
		t.Fatalf("CreateChannel text: %v", err)
	}
	if text.Name != "general" || text.Topic == nil || *text.Topic != topic ||
		text.Position != 0 || text.NSFW || text.SlowmodeSeconds != 0 {
		t.Fatalf("text channel = %+v", text)
	}

	voice, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: room.ID,
		Type:   "voice",
		Name:   "General",
	})
	if err != nil {
		t.Fatalf("CreateChannel voice: %v", err)
	}
	if voice.Position != 1 || voice.Topic != nil {
		t.Fatalf("voice channel = %+v", voice)
	}

	video, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: room.ID,
		Type:   "video",
		Name:   "Screen",
	})
	if err != nil {
		t.Fatalf("CreateChannel video: %v", err)
	}
	if video.Position != 2 {
		t.Fatalf("video position = %d", video.Position)
	}

	_, err = community.CreateChannel(ctx, CreateChannelInput{
		RoomID: room.ID,
		Type:   "forum",
		Name:   "Unsupported",
	})
	wantDomainCode(t, err, "invalid_request")
}

func TestChannelValidationAndUpdate(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	room, err := community.CreateRoom(ctx, CreateRoomInput{Name: "General"})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	channel, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: room.ID,
		Type:   "text",
		Name:   "general",
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	if _, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: "rm_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Type:   "text",
		Name:   "missing",
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing room error = %v", err)
	}

	if _, err := community.UpdateChannel(ctx, channel.ID, UpdateChannelInput{}); err == nil {
		t.Fatal("empty channel update was accepted")
	}
	if _, err := community.UpdateChannel(ctx, channel.ID, UpdateChannelInput{
		SlowmodeSeconds: intPtr(21601),
	}); err == nil {
		t.Fatal("slowmode above maximum was accepted")
	}

	cleared, err := community.UpdateChannel(ctx, channel.ID, UpdateChannelInput{
		TopicSet:        true,
		Topic:           nil,
		NSFW:            boolPtr(true),
		SlowmodeSeconds: intPtr(30),
	})
	if err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}
	if cleared.Topic != nil || !cleared.NSFW || cleared.SlowmodeSeconds != 30 {
		t.Fatalf("cleared channel = %+v", cleared)
	}

	if err := community.DeleteChannel(ctx, channel.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	if _, err := community.GetChannel(ctx, channel.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetChannel after delete = %v", err)
	}
}

func TestListChannelsOrderAndFilter(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	firstRoom, err := community.CreateRoom(ctx, CreateRoomInput{Name: "First"})
	if err != nil {
		t.Fatalf("CreateRoom first: %v", err)
	}
	secondRoom, err := community.CreateRoom(ctx, CreateRoomInput{Name: "Second"})
	if err != nil {
		t.Fatalf("CreateRoom second: %v", err)
	}
	secondChannel, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: secondRoom.ID, Type: "text", Name: "second",
	})
	if err != nil {
		t.Fatalf("CreateChannel second: %v", err)
	}
	firstChannel, err := community.CreateChannel(ctx, CreateChannelInput{
		RoomID: firstRoom.ID, Type: "text", Name: "first",
	})
	if err != nil {
		t.Fatalf("CreateChannel first: %v", err)
	}

	channels, total, err := community.ListChannels(ctx, "", 0, 10)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if total != 2 || len(channels) != 2 || channels[0].ID != firstChannel.ID || channels[1].ID != secondChannel.ID {
		t.Fatalf("channels = %+v total=%d", channels, total)
	}

	filtered, filteredTotal, err := community.ListChannels(ctx, firstRoom.ID, 0, 10)
	if err != nil {
		t.Fatalf("ListChannels filtered: %v", err)
	}
	if filteredTotal != 1 || len(filtered) != 1 || filtered[0].ID != firstChannel.ID {
		t.Fatalf("filtered = %+v total=%d", filtered, filteredTotal)
	}
}

func TestEnsureDefaultsIsIdempotent(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	created, err := community.EnsureDefaults(ctx)
	if err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}
	if !created {
		t.Fatal("first EnsureDefaults reported no work")
	}
	rooms, total, err := community.ListRooms(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	if total != 1 || len(rooms) != 1 || rooms[0].Name != "Welcome" {
		t.Fatalf("rooms = %+v total=%d", rooms, total)
	}
	channels, channelTotal, err := community.ListChannels(ctx, rooms[0].ID, 0, 10)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if channelTotal != 2 || len(channels) != 2 {
		t.Fatalf("channels = %+v total=%d", channels, channelTotal)
	}
	if channels[0].Type != "text" || channels[0].Name != "general" || channels[1].Type != "voice" {
		t.Fatalf("default channels = %+v", channels)
	}

	created, err = community.EnsureDefaults(ctx)
	if err != nil {
		t.Fatalf("second EnsureDefaults: %v", err)
	}
	if created {
		t.Fatal("second EnsureDefaults reported work")
	}
}

func TestDomainTimestampFormat(t *testing.T) {
	community, _ := newTestCommunity(t)
	ctx := context.Background()

	room, err := community.CreateRoom(ctx, CreateRoomInput{Name: "Time"})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if got := room.CreatedAt.Format("2006-01-02T15:04:05.000Z"); got != "2026-12-08T12:00:00.000Z" {
		t.Fatalf("created_at = %q", got)
	}
}

func intPtr(value int) *int { return &value }

func boolPtr(value bool) *bool { return &value }
