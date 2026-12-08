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
	"github.com/huginn/huginn-nest/internal/protocol"
)

func testChannel(t *testing.T, st *Store, label string) (Room, Channel) {
	t.Helper()
	ctx := context.Background()
	roomID, _ := id.New("rm")
	room, err := st.CreateRoom(ctx, Room{ID: roomID, Name: "Room " + label, CreatedAt: authTestNow})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	channelID, _ := id.New("chn")
	channel, err := st.CreateChannel(ctx, Channel{
		ID:        channelID,
		RoomID:    room.ID,
		Type:      "text",
		Name:      "channel-" + label,
		CreatedAt: authTestNow,
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	return room, channel
}

func testMessage(t *testing.T, st *Store, channelID, authorID, nonce string) string {
	t.Helper()
	messageID, _ := id.New("msg")
	_, err := st.db.ExecContext(context.Background(), `
		INSERT INTO messages (
			id, channel_id, author_id, content, embeds, nonce,
			mention_everyone, created_at
		) VALUES (?, ?, ?, 'hello', '[]', ?, 0, ?)
	`, messageID, channelID, authorID, nonce, protocol.FormatTimestamp(authTestNow))
	if err != nil {
		t.Fatalf("insert test message: %v", err)
	}
	return messageID
}

func testAttachment(t *testing.T, st *Store, channelID, uploaderID, messageID, key string, createdAt time.Time) Attachment {
	t.Helper()
	attachmentID, _ := id.New("att")
	var message *string
	if messageID != "" {
		message = &messageID
	}
	width, height := 10, 20
	attachment, err := st.CreateAttachment(context.Background(), Attachment{
		ID:          attachmentID,
		MessageID:   message,
		ChannelID:   channelID,
		UploaderID:  uploaderID,
		Filename:    "file.png",
		ContentType: "image/png",
		SizeBytes:   9,
		StorageKey:  key,
		Width:       &width,
		Height:      &height,
		CreatedAt:   createdAt,
	})
	if err != nil {
		t.Fatalf("CreateAttachment: %v", err)
	}
	return attachment
}

func TestAttachmentStoreAndHydration(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("attach-user"), "attachuser", authTestNow)
	_, channel := testChannel(t, st, "attach")
	messageID := testMessage(t, st, channel.ID, user.ID, "nonce-attach-0001")

	attachment := testAttachment(t, st, channel.ID, user.ID, messageID, "storage-key-one", authTestNow)
	loaded, err := st.AttachmentByID(ctx, attachment.ID)
	if err != nil {
		t.Fatalf("AttachmentByID: %v", err)
	}
	if loaded.MessageID == nil || *loaded.MessageID != messageID ||
		loaded.Width == nil || *loaded.Width != 10 || loaded.Height == nil || *loaded.Height != 20 {
		t.Fatalf("loaded attachment = %+v", loaded)
	}

	byMessage, err := st.AttachmentsByMessageIDs(ctx, []string{messageID})
	if err != nil {
		t.Fatalf("AttachmentsByMessageIDs: %v", err)
	}
	if len(byMessage[messageID]) != 1 || byMessage[messageID][0].ID != attachment.ID {
		t.Fatalf("attachments by message = %+v", byMessage)
	}

	if _, err := st.AttachmentByID(ctx, "att_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing attachment = %v, want ErrNotFound", err)
	}
}

func TestReactionStore(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	userA := seedMember(t, st, testPublicKey("react-a"), "reacta", authTestNow)
	userB := seedMember(t, st, testPublicKey("react-b"), "reactb", authTestNow)
	_, channel := testChannel(t, st, "react")
	messageID := testMessage(t, st, channel.ID, userA.ID, "nonce-react-0001")

	count, changed, err := st.AddReaction(ctx, messageID, userA.ID, "👍", authTestNow)
	if err != nil || count != 1 || !changed {
		t.Fatalf("first add = %d/%v/%v", count, changed, err)
	}
	count, changed, err = st.AddReaction(ctx, messageID, userA.ID, "👍", authTestNow)
	if err != nil || count != 1 || changed {
		t.Fatalf("duplicate add = %d/%v/%v", count, changed, err)
	}
	count, changed, err = st.AddReaction(ctx, messageID, userB.ID, "👍", authTestNow)
	if err != nil || count != 2 || !changed {
		t.Fatalf("second user add = %d/%v/%v", count, changed, err)
	}

	summaries, err := st.ReactionSummaries(ctx, []string{messageID}, userA.ID)
	if err != nil {
		t.Fatalf("ReactionSummaries: %v", err)
	}
	if len(summaries[messageID]) != 1 {
		t.Fatalf("summaries = %+v", summaries)
	}
	summary := summaries[messageID][0]
	if summary.Emoji != "👍" || summary.Count != 2 || !summary.Me {
		t.Fatalf("summary = %+v", summary)
	}
	otherView, _ := st.ReactionSummaries(ctx, []string{messageID}, "usr_not_reacted")
	if otherView[messageID][0].Me {
		t.Fatal("Me is true for a viewer who did not react")
	}

	count, changed, err = st.RemoveReaction(ctx, messageID, userA.ID, "👍")
	if err != nil || count != 1 || !changed {
		t.Fatalf("remove = %d/%v/%v", count, changed, err)
	}
	count, changed, err = st.RemoveReaction(ctx, messageID, userA.ID, "👍")
	if err != nil || count != 1 || changed {
		t.Fatalf("duplicate remove = %d/%v/%v", count, changed, err)
	}
}

func TestFileDeletionQueue(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("queue-user"), "queueuser", authTestNow)
	_, channel := testChannel(t, st, "queue")
	attachment := testAttachment(t, st, channel.ID, user.ID, "", "orphan-key", authTestNow.Add(-25*time.Hour))

	pruned, err := st.PruneUnattachedAttachments(ctx, authTestNow.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("PruneUnattachedAttachments: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("pruned = %d, want 1", pruned)
	}
	if _, err := st.AttachmentByID(ctx, attachment.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pruned attachment = %v, want ErrNotFound", err)
	}

	due, err := st.DueFileDeletions(ctx, authTestNow, 10)
	if err != nil {
		t.Fatalf("DueFileDeletions: %v", err)
	}
	if len(due) != 1 || due[0].StorageKey != "orphan-key" || due[0].Attempts != 0 {
		t.Fatalf("due = %+v", due)
	}
	deletionID := due[0].ID
	if err := st.RetryFileDeletion(ctx, deletionID, 1, authTestNow.Add(time.Minute)); err != nil {
		t.Fatalf("RetryFileDeletion: %v", err)
	}
	due, _ = st.DueFileDeletions(ctx, authTestNow, 10)
	if len(due) != 0 {
		t.Fatalf("due before retry time = %+v", due)
	}
	due, _ = st.DueFileDeletions(ctx, authTestNow.Add(2*time.Minute), 10)
	if len(due) != 1 || due[0].Attempts != 1 {
		t.Fatalf("due after retry = %+v", due)
	}
	if err := st.CompleteFileDeletion(ctx, deletionID); err != nil {
		t.Fatalf("CompleteFileDeletion: %v", err)
	}
	due, _ = st.DueFileDeletions(ctx, authTestNow.Add(2*time.Minute), 10)
	if len(due) != 0 {
		t.Fatalf("due after complete = %+v", due)
	}
}

func TestCreateMessageAttachesFiles(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("attach-message-user"), "attachmessage", authTestNow)
	_, channel := testChannel(t, st, "attach-message")
	attachment := testAttachment(t, st, channel.ID, user.ID, "", "message-key", authTestNow)

	messageID, _ := id.New("msg")
	_, err := st.CreateMessage(ctx, Message{
		ID:        messageID,
		ChannelID: channel.ID,
		AuthorID:  user.ID,
		Content:   "",
		Embeds:    json.RawMessage(`[]`),
		Nonce:     "nonce-attach-message",
		CreatedAt: authTestNow,
	}, nil, []string{attachment.ID})
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}

	claimed, err := st.AttachmentByID(ctx, attachment.ID)
	if err != nil {
		t.Fatalf("AttachmentByID: %v", err)
	}
	if claimed.MessageID == nil || *claimed.MessageID != messageID {
		t.Fatalf("claimed attachment = %+v", claimed)
	}
	loaded, err := st.MessageByID(ctx, messageID)
	if err != nil {
		t.Fatalf("MessageByID: %v", err)
	}
	if len(loaded.Attachments) != 1 || loaded.Attachments[0].ID != attachment.ID {
		t.Fatalf("message attachments = %+v", loaded.Attachments)
	}

	reusedID, _ := id.New("msg")
	_, err = st.CreateMessage(ctx, Message{
		ID:        reusedID,
		ChannelID: channel.ID,
		AuthorID:  user.ID,
		Content:   "reuse",
		Embeds:    json.RawMessage(`[]`),
		Nonce:     "nonce-attach-reuse",
		CreatedAt: authTestNow,
	}, nil, []string{attachment.ID})
	if !errors.Is(err, ErrAttachmentUnavailable) {
		t.Fatalf("reuse error = %v, want ErrAttachmentUnavailable", err)
	}
	if _, err := st.MessageByAuthorNonce(ctx, user.ID, "nonce-attach-reuse"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed message was not rolled back: %v", err)
	}
}

func TestMessageDeleteQueuesAttachment(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("delete-attach"), "deleteattach", authTestNow)
	_, channel := testChannel(t, st, "delete")
	messageID := testMessage(t, st, channel.ID, user.ID, "nonce-delete-attach")
	testAttachment(t, st, channel.ID, user.ID, messageID, "deleted-key", authTestNow)

	deleted, err := st.DeleteMessage(ctx, messageID)
	if err != nil || !deleted {
		t.Fatalf("DeleteMessage = %v/%v", deleted, err)
	}
	due, err := st.DueFileDeletions(ctx, time.Now().UTC().Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("DueFileDeletions: %v", err)
	}
	if len(due) != 1 || due[0].StorageKey != "deleted-key" {
		t.Fatalf("due = %+v", due)
	}
}

func TestChannelDeleteQueuesAttachments(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("channel-delete"), "channeldelete", authTestNow)
	_, channel := testChannel(t, st, "channel-delete")
	messageID := testMessage(t, st, channel.ID, user.ID, "nonce-channel-delete")
	testAttachment(t, st, channel.ID, user.ID, messageID, "channel-attached-key", authTestNow)
	testAttachment(t, st, channel.ID, user.ID, "", "channel-orphan-key", authTestNow)

	if err := st.DeleteChannel(ctx, channel.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	due, err := st.DueFileDeletions(ctx, time.Now().UTC().Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("DueFileDeletions: %v", err)
	}
	keys := map[string]bool{}
	for _, deletion := range due {
		keys[deletion.StorageKey] = true
	}
	if !keys["channel-attached-key"] || !keys["channel-orphan-key"] {
		t.Fatalf("queued keys = %v", keys)
	}
}
