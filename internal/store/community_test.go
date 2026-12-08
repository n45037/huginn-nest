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

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/protocol"
)

var communityTestNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func newTestRoom(t *testing.T, st *Store, name string, position int) Room {
	t.Helper()
	roomID, err := id.New("rm")
	if err != nil {
		t.Fatalf("room id: %v", err)
	}
	room, err := st.CreateRoom(context.Background(), Room{
		ID:        roomID,
		Name:      name,
		Position:  position,
		CreatedAt: communityTestNow,
	})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	return room
}

func newTestChannel(t *testing.T, st *Store, roomID, name, channelType string, position int) Channel {
	t.Helper()
	channelID, err := id.New("chn")
	if err != nil {
		t.Fatalf("channel id: %v", err)
	}
	topic := "Topic"
	channel, err := st.CreateChannel(context.Background(), Channel{
		ID:        channelID,
		RoomID:    roomID,
		Type:      channelType,
		Name:      name,
		Topic:     &topic,
		Position:  position,
		CreatedAt: communityTestNow,
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	return channel
}

func TestRoomStoreCRUD(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	second := newTestRoom(t, st, "Second", 1)
	first := newTestRoom(t, st, "First", 0)

	rooms, total, err := st.ListRooms(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	if total != 2 || len(rooms) != 2 {
		t.Fatalf("rooms = %d/%d", len(rooms), total)
	}
	if rooms[0].ID != first.ID || rooms[1].ID != second.ID {
		t.Fatalf("room order = %s, %s", rooms[0].Name, rooms[1].Name)
	}

	name := "Renamed"
	position := 5
	updated, err := st.UpdateRoom(ctx, second.ID, RoomPatch{Name: &name, Position: &position}, communityTestNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("UpdateRoom: %v", err)
	}
	if updated.Name != name || updated.Position != position {
		t.Fatalf("updated room = %+v", updated)
	}

	if err := st.DeleteRoom(ctx, first.ID); err != nil {
		t.Fatalf("DeleteRoom: %v", err)
	}
	if _, err := st.GetRoom(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRoom after delete = %v", err)
	}

	newTestChannel(t, st, second.ID, "channel", "text", 0)
	if err := st.DeleteRoom(ctx, second.ID); !errors.Is(err, ErrRoomNotEmpty) {
		t.Fatalf("DeleteRoom with channels = %v, want ErrRoomNotEmpty", err)
	}
	if err := st.DeleteRoom(ctx, "rm_01ARZ3NDEKTSV4RRFFQ69G5FAV"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteRoom unknown = %v", err)
	}
}

func TestRoomStorePaginationAndNextPosition(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		newTestRoom(t, st, string(rune('A'+i)), i)
	}
	rooms, total, err := st.ListRooms(ctx, 1, 1)
	if err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	if total != 3 || len(rooms) != 1 || rooms[0].Position != 1 {
		t.Fatalf("page = %+v total=%d", rooms, total)
	}

	position, err := st.NextRoomPosition(ctx)
	if err != nil {
		t.Fatalf("NextRoomPosition: %v", err)
	}
	if position != 3 {
		t.Fatalf("next position = %d, want 3", position)
	}

	newTestRoom(t, st, "Max", 1000)
	position, err = st.NextRoomPosition(ctx)
	if err != nil {
		t.Fatalf("NextRoomPosition at max: %v", err)
	}
	if position != 1000 {
		t.Fatalf("next position at max = %d, want 1000", position)
	}
}

func TestChannelStoreCRUDAndOrdering(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	firstRoom := newTestRoom(t, st, "First", 0)
	secondRoom := newTestRoom(t, st, "Second", 1)

	secondRoomChannel := newTestChannel(t, st, secondRoom.ID, "second-room", "voice", 0)
	firstRoomLater := newTestChannel(t, st, firstRoom.ID, "later", "text", 2)
	firstRoomEarlier := newTestChannel(t, st, firstRoom.ID, "earlier", "text", 1)

	channels, total, err := st.ListChannels(ctx, "", 0, 10)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if total != 3 || len(channels) != 3 {
		t.Fatalf("channels = %d/%d", len(channels), total)
	}
	want := []string{firstRoomEarlier.ID, firstRoomLater.ID, secondRoomChannel.ID}
	for i, channel := range channels {
		if channel.ID != want[i] {
			t.Errorf("channel %d = %s, want %s", i, channel.ID, want[i])
		}
	}

	filtered, filteredTotal, err := st.ListChannels(ctx, firstRoom.ID, 0, 10)
	if err != nil {
		t.Fatalf("ListChannels filtered: %v", err)
	}
	if filteredTotal != 2 || len(filtered) != 2 {
		t.Fatalf("filtered = %d/%d", len(filtered), filteredTotal)
	}

	channel, err := st.GetChannel(ctx, secondRoomChannel.ID)
	if err != nil {
		t.Fatalf("GetChannel: %v", err)
	}
	if channel.Topic == nil || *channel.Topic != "Topic" {
		t.Fatalf("topic = %v", channel.Topic)
	}

	name := "renamed"
	position := 4
	nsfw := true
	slowmode := 30
	updated, err := st.UpdateChannel(ctx, channel.ID, ChannelPatch{
		Name:            &name,
		TopicSet:        true,
		Topic:           nil,
		Position:        &position,
		NSFW:            &nsfw,
		SlowmodeSeconds: &slowmode,
	}, communityTestNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}
	if updated.Name != name || updated.Position != position || !updated.NSFW ||
		updated.SlowmodeSeconds != slowmode || updated.Topic != nil {
		t.Fatalf("updated channel = %+v", updated)
	}

	next, err := st.NextChannelPosition(ctx, firstRoom.ID)
	if err != nil {
		t.Fatalf("NextChannelPosition: %v", err)
	}
	if next != 3 {
		t.Fatalf("next channel position = %d, want 3", next)
	}

	if err := st.DeleteChannel(ctx, secondRoomChannel.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	if _, err := st.GetChannel(ctx, secondRoomChannel.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetChannel after delete = %v", err)
	}
	if err := st.DeleteChannel(ctx, "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteChannel unknown = %v", err)
	}
}

func TestBootstrapCommunity(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	roomID, err := id.New("rm")
	if err != nil {
		t.Fatalf("room id: %v", err)
	}
	textID, err := id.New("chn")
	if err != nil {
		t.Fatalf("text id: %v", err)
	}
	voiceID, err := id.New("chn")
	if err != nil {
		t.Fatalf("voice id: %v", err)
	}

	room := Room{ID: roomID, Name: "Welcome", Position: 0, CreatedAt: communityTestNow}
	channels := []Channel{
		{ID: textID, RoomID: roomID, Type: "text", Name: "general", Position: 0, CreatedAt: communityTestNow},
		{ID: voiceID, RoomID: roomID, Type: "voice", Name: "General", Position: 1, CreatedAt: communityTestNow},
	}

	created, err := st.BootstrapCommunity(ctx, room, channels, communityTestNow)
	if err != nil {
		t.Fatalf("BootstrapCommunity: %v", err)
	}
	if !created {
		t.Fatal("first bootstrap reported no work")
	}

	rooms, total, err := st.ListRooms(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	if total != 1 || len(rooms) != 1 || rooms[0].ID != roomID {
		t.Fatalf("rooms = %+v total=%d", rooms, total)
	}
	listed, channelTotal, err := st.ListChannels(ctx, roomID, 0, 10)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if channelTotal != 2 || len(listed) != 2 {
		t.Fatalf("channels = %d/%d", len(listed), channelTotal)
	}

	created, err = st.BootstrapCommunity(ctx, room, channels, communityTestNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("second BootstrapCommunity: %v", err)
	}
	if created {
		t.Fatal("second bootstrap reported work")
	}

	// Deleting the defaults must not recreate them on the next start.
	if err := st.DeleteChannel(ctx, textID); err != nil {
		t.Fatalf("DeleteChannel text: %v", err)
	}
	if err := st.DeleteChannel(ctx, voiceID); err != nil {
		t.Fatalf("DeleteChannel voice: %v", err)
	}
	if err := st.DeleteRoom(ctx, roomID); err != nil {
		t.Fatalf("DeleteRoom: %v", err)
	}
	created, err = st.BootstrapCommunity(ctx, room, channels, communityTestNow.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("third BootstrapCommunity: %v", err)
	}
	if created {
		t.Fatal("bootstrap recreated defaults after deletion")
	}
}

func TestCommunityTimestampsUseProtocolFormat(t *testing.T) {
	st := openMigratedStore(t)
	room := newTestRoom(t, st, "Time", 0)

	var createdAt string
	if err := st.db.QueryRowContext(context.Background(),
		`SELECT created_at FROM rooms WHERE id = ?`, room.ID,
	).Scan(&createdAt); err != nil {
		t.Fatalf("read created_at: %v", err)
	}
	if createdAt != protocol.FormatTimestamp(communityTestNow) {
		t.Fatalf("created_at = %q", createdAt)
	}
}
