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
	"testing"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

func domainAttachment(t *testing.T, st *store.Store, channelID, uploaderID, key string) store.Attachment {
	t.Helper()
	attachmentID, err := id.New("att")
	if err != nil {
		t.Fatalf("attachment id: %v", err)
	}
	attachment, err := st.CreateAttachment(context.Background(), store.Attachment{
		ID:          attachmentID,
		ChannelID:   channelID,
		UploaderID:  uploaderID,
		Filename:    "file.png",
		ContentType: "image/png",
		SizeBytes:   10,
		StorageKey:  key,
		CreatedAt:   domainTestNow,
	})
	if err != nil {
		t.Fatalf("CreateAttachment: %v", err)
	}
	return attachment
}

func TestCreateMessageWithAttachments(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)
	attachment := domainAttachment(t, st, channel.ID, author.ID, "domain-attachment-key")

	message, replayed, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content:       "",
		Nonce:         "nonce-attach-domain-1",
		AttachmentIDs: []string{attachment.ID},
	}, author, true)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	if replayed {
		t.Fatal("fresh create reported a replay")
	}
	if len(message.Attachments) != 1 || message.Attachments[0].ID != attachment.ID {
		t.Fatalf("attachments = %+v", message.Attachments)
	}
	if message.Attachments[0].MessageID == nil || *message.Attachments[0].MessageID != message.ID {
		t.Fatalf("attachment message_id = %+v", message.Attachments[0].MessageID)
	}

	again, replayed, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content:       "",
		Nonce:         "nonce-attach-domain-1",
		AttachmentIDs: []string{attachment.ID},
	}, author, true)
	if err != nil || !replayed || again.ID != message.ID {
		t.Fatalf("replay = %+v/%v/%v", again, replayed, err)
	}

	other := domainAttachment(t, st, channel.ID, author.ID, "domain-attachment-other")
	_, _, err = community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content:       "",
		Nonce:         "nonce-attach-domain-1",
		AttachmentIDs: []string{other.ID},
	}, author, true)
	if err == nil {
		t.Fatal("different attachment replay was accepted")
	}
	wantDomainCode(t, err, "nonce_conflict")

	otherUser := newDomainUser(t, st, "otherowner")
	foreign := domainAttachment(t, st, channel.ID, otherUser.ID, "domain-attachment-foreign")
	_, _, err = community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content:       "foreign",
		Nonce:         "nonce-attach-domain-2",
		AttachmentIDs: []string{foreign.ID},
	}, author, true)
	if err == nil {
		t.Fatal("CreateMessage accepted another user's attachment")
	}
	wantDomainCode(t, err, "invalid_request")

	_, _, err = community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content:       "duplicate",
		Nonce:         "nonce-attach-domain-3",
		AttachmentIDs: []string{other.ID, other.ID},
	}, author, true)
	if err == nil {
		t.Fatal("CreateMessage accepted duplicate attachment IDs")
	}
	wantDomainCode(t, err, "invalid_request")
}
