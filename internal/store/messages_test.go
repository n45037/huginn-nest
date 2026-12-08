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
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
)

func newTestMessage(t *testing.T, st *Store, channelID, authorID, content, nonce string, at time.Time) Message {
	t.Helper()
	messageID, err := id.New("msg")
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	message, err := st.CreateMessage(context.Background(), Message{
		ID:        messageID,
		ChannelID: channelID,
		AuthorID:  authorID,
		Content:   content,
		Embeds:    json.RawMessage(`[]`),
		Nonce:     nonce,
		CreatedAt: at,
	}, nil, nil)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	return message
}

func TestMessageStoreCRUDAndNonce(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	room := newTestRoom(t, st, "General", 0)
	channel := newTestChannel(t, st, room.ID, "general", "text", 0)
	user := registerTestUser(t, st, testPublicKey("message-author"), "messageauthor")
	mention := registerTestUser(t, st, testPublicKey("message-mention"), "messagemention")

	messageID, err := id.New("msg")
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	message, err := st.CreateMessage(ctx, Message{
		ID:        messageID,
		ChannelID: channel.ID,
		AuthorID:  user.ID,
		Content:   "hello",
		Embeds:    json.RawMessage(`[{"type":"gif","url":"https://example.test/a.gif"}]`),
		Nonce:     "nonce-0000000000001",
		CreatedAt: communityTestNow,
	}, []string{mention.ID}, nil)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}

	loaded, err := st.MessageByID(ctx, message.ID)
	if err != nil {
		t.Fatalf("MessageByID: %v", err)
	}
	if loaded.Content != "hello" || loaded.Author.ID != user.ID {
		t.Fatalf("loaded = %+v", loaded)
	}
	if len(loaded.Mentions) != 1 || loaded.Mentions[0].ID != mention.ID {
		t.Fatalf("mentions = %+v", loaded.Mentions)
	}
	if string(loaded.Embeds) != `[{"type":"gif","url":"https://example.test/a.gif"}]` {
		t.Fatalf("embeds = %s", loaded.Embeds)
	}

	byNonce, err := st.MessageByAuthorNonce(ctx, user.ID, "nonce-0000000000001")
	if err != nil || byNonce.ID != message.ID {
		t.Fatalf("MessageByAuthorNonce = %+v, %v", byNonce, err)
	}

	_, err = st.CreateMessage(ctx, Message{
		ID:        messageID + "X",
		ChannelID: channel.ID,
		AuthorID:  user.ID,
		Content:   "different",
		Embeds:    json.RawMessage(`[]`),
		Nonce:     "nonce-0000000000001",
		CreatedAt: communityTestNow.Add(time.Second),
	}, nil, nil)
	if !errors.Is(err, ErrNonceExists) {
		t.Fatalf("duplicate nonce error = %v", err)
	}

	editedAt := communityTestNow.Add(2 * time.Minute)
	if err := st.UpdateMessage(ctx, message.ID, "edited", json.RawMessage(`[]`), true, nil, editedAt); err != nil {
		t.Fatalf("UpdateMessage: %v", err)
	}
	updated, err := st.MessageByID(ctx, message.ID)
	if err != nil {
		t.Fatalf("MessageByID updated: %v", err)
	}
	if updated.Content != "edited" || updated.EditedAt == nil || !updated.MentionEveryone {
		t.Fatalf("updated = %+v", updated)
	}
	if len(updated.Mentions) != 0 {
		t.Fatalf("mentions after update = %+v", updated.Mentions)
	}

	deleted, err := st.DeleteMessage(ctx, message.ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteMessage = %v, %v", deleted, err)
	}
	if _, err := st.MessageByID(ctx, message.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MessageByID after delete = %v", err)
	}
	deleted, err = st.DeleteMessage(ctx, message.ID)
	if err != nil || deleted {
		t.Fatalf("second DeleteMessage = %v, %v", deleted, err)
	}
}

func TestMessageStorePagination(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	room := newTestRoom(t, st, "General", 0)
	channel := newTestChannel(t, st, room.ID, "general", "text", 0)
	otherRoom := newTestRoom(t, st, "Other", 1)
	otherChannel := newTestChannel(t, st, otherRoom.ID, "other", "text", 0)
	user := registerTestUser(t, st, testPublicKey("page-author"), "pageauthor")

	messages := make([]Message, 0, 5)
	for i := 0; i < 5; i++ {
		messages = append(messages, newTestMessage(t, st, channel.ID, user.ID, string(rune('A'+i)), "nonce-page-"+string(rune('0'+i))+"-0", communityTestNow.Add(time.Duration(i)*time.Second)))
	}
	otherMessage := newTestMessage(t, st, otherChannel.ID, user.ID, "other", "nonce-page-other", communityTestNow.Add(10*time.Second))

	newest, err := st.ListMessages(ctx, channel.ID, MessagesNewest, "", 2)
	if err != nil {
		t.Fatalf("newest: %v", err)
	}
	if len(newest.Items) != 2 || newest.Items[0].ID != messages[3].ID || newest.Items[1].ID != messages[4].ID {
		t.Fatalf("newest items = %+v", newest.Items)
	}
	if !newest.HasOlder || newest.HasNewer {
		t.Fatalf("newest flags = %+v", newest)
	}

	before, err := st.ListMessages(ctx, channel.ID, MessagesBefore, messages[2].ID, 2)
	if err != nil {
		t.Fatalf("before: %v", err)
	}
	if len(before.Items) != 2 || before.Items[0].ID != messages[0].ID || before.Items[1].ID != messages[1].ID {
		t.Fatalf("before items = %+v", before.Items)
	}
	if before.HasOlder || !before.HasNewer {
		t.Fatalf("before flags = %+v", before)
	}

	after, err := st.ListMessages(ctx, channel.ID, MessagesAfter, messages[2].ID, 2)
	if err != nil {
		t.Fatalf("after: %v", err)
	}
	if len(after.Items) != 2 || after.Items[0].ID != messages[3].ID || after.Items[1].ID != messages[4].ID {
		t.Fatalf("after items = %+v", after.Items)
	}
	if !after.HasOlder || after.HasNewer {
		t.Fatalf("after flags = %+v", after)
	}

	around, err := st.ListMessages(ctx, channel.ID, MessagesAround, messages[2].ID, 3)
	if err != nil {
		t.Fatalf("around: %v", err)
	}
	if len(around.Items) != 3 {
		t.Fatalf("around items = %+v", around.Items)
	}
	foundCursor := false
	for _, message := range around.Items {
		if message.ID == messages[2].ID {
			foundCursor = true
		}
		if message.ChannelID != channel.ID {
			t.Fatalf("around leaked another channel: %+v", message)
		}
	}
	if !foundCursor {
		t.Fatalf("around did not include cursor: %+v", around.Items)
	}

	if _, err := st.ListMessages(ctx, channel.ID, MessagesBefore, otherMessage.ID, 2); !errors.Is(err, ErrInvalidMessageCursor) {
		t.Fatalf("cross-channel cursor error = %v", err)
	}
	if _, err := st.ListMessages(ctx, channel.ID, MessagesBefore, "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV", 2); !errors.Is(err, ErrInvalidMessageCursor) {
		t.Fatalf("unknown cursor error = %v", err)
	}
}
