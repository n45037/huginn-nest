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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

func newDomainUser(t *testing.T, st *store.Store, username string) store.User {
	t.Helper()
	ctx := context.Background()
	challenge := fmt.Sprintf("%-43s", "c-"+username)
	key := fmt.Sprintf("%-43s", "k-"+username)
	if err := st.CreateAuthChallenge(ctx, store.AuthChallenge{
		Challenge: challenge,
		PublicKey: key,
		NestID:    "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		CreatedAt: domainTestNow,
		ExpiresAt: domainTestNow.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	userID, err := id.New("usr")
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	user, err := st.RegisterUser(ctx, store.NewUser{
		ID:          userID,
		PublicKey:   key,
		Username:    username,
		DisplayName: username,
		Challenge:   challenge,
		NestID:      "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Now:         domainTestNow,
	})
	if err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}
	return user
}

func newMessageChannel(t *testing.T, community *Community, st *store.Store) (store.User, store.Channel) {
	t.Helper()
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
	return newDomainUser(t, st, "author"), channel
}

func TestCreateMessageIdempotencyAndSlowmode(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)

	input := CreateMessageInput{
		Content: "hello",
		Nonce:   "nonce-1234567890123",
	}
	created, replayed, err := community.CreateMessage(ctx, channel.ID, input, author, true)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	if replayed || created.ID == "" || created.Author.ID != author.ID {
		t.Fatalf("created = %+v replayed=%v", created, replayed)
	}

	again, replayed, err := community.CreateMessage(ctx, channel.ID, input, author, true)
	if err != nil {
		t.Fatalf("replay CreateMessage: %v", err)
	}
	if !replayed || again.ID != created.ID {
		t.Fatalf("replay = %+v replayed=%v", again, replayed)
	}

	_, _, err = community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "different",
		Nonce:   input.Nonce,
	}, author, true)
	wantDomainCode(t, err, "nonce_conflict")

	// Slowmode rejects a second message before the delay.
	if _, err := community.UpdateChannel(ctx, channel.ID, UpdateChannelInput{
		SlowmodeSeconds: intPtr(60),
	}); err != nil {
		t.Fatalf("set slowmode: %v", err)
	}
	_, _, err = community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "second",
		Nonce:   "nonce-1234567890124",
	}, author, true)
	wantDomainCode(t, err, "rate_limited")
	var domainErr *Error
	if !errors.As(err, &domainErr) || domainErr.RetryAfter < 1 {
		t.Fatalf("slowmode error = %#v", domainErr)
	}
}

func TestMessageContentAndEmbedsValidation(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)

	tests := []struct {
		name  string
		input CreateMessageInput
	}{
		{name: "empty", input: CreateMessageInput{Nonce: "nonce-1234567890123"}},
		{name: "whitespace", input: CreateMessageInput{Content: "   ", Nonce: "nonce-1234567890123"}},
		{name: "bad nonce", input: CreateMessageInput{Content: "hi", Nonce: "short"}},
		{name: "long content", input: CreateMessageInput{Content: strings.Repeat("x", 4001), Nonce: "nonce-1234567890123"}},
		{name: "attachment ids", input: CreateMessageInput{
			Content: "hi", Nonce: "nonce-1234567890123",
			AttachmentIDs: []string{"att_01ARZ3NDEKTSV4RRFFQ69G5FAV"},
		}},
		{name: "insecure embed", input: CreateMessageInput{
			Content: "hi", Nonce: "nonce-1234567890123",
			Embeds: []Embed{{Type: "gif", URL: "http://example.test/a.gif"}},
		}},
		{name: "gif missing fields", input: CreateMessageInput{
			Content: "hi", Nonce: "nonce-1234567890123",
			Embeds: []Embed{{Type: "gif", URL: "https://example.test/a.gif"}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := community.CreateMessage(ctx, channel.ID, tt.input, author, true)
			wantDomainCode(t, err, "invalid_request")
		})
	}

	title := "excited"
	rating := "pg"
	valid := CreateMessageInput{
		Content: "hi",
		Nonce:   "nonce-1234567890123",
		Embeds: []Embed{{
			Type:       "gif",
			Provider:   "klipy",
			ProviderID: "test-only-gif-0001",
			URL:        "https://static2.klipy.example.test/full/a.gif",
			PreviewURL: "https://static2.klipy.example.test/preview/a.webp",
			Width:      480,
			Height:     270,
			Title:      &title,
			Rating:     &rating,
		}},
	}
	message, _, err := community.CreateMessage(ctx, channel.ID, valid, author, true)
	if err != nil {
		t.Fatalf("valid embed: %v", err)
	}
	var embeds []Embed
	if err := json.Unmarshal(message.Embeds, &embeds); err != nil || len(embeds) != 1 {
		t.Fatalf("embeds = %s, %v", message.Embeds, err)
	}
}

func TestMessageMentions(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)
	ada := newDomainUser(t, st, "ada")
	grace := newDomainUser(t, st, "grace")

	message, _, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "hello @ada and @grace and @everyone",
		Nonce:   "nonce-mention-0001",
	}, author, true)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	if len(message.Mentions) != 2 || message.Mentions[0].ID != ada.ID || message.Mentions[1].ID != grace.ID {
		t.Fatalf("mentions = %+v", message.Mentions)
	}
	if !message.MentionEveryone {
		t.Fatal("mention_everyone = false, want true")
	}

	plain, _, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "hello @ada and @everyone",
		Nonce:   "nonce-mention-0002",
	}, author, false)
	if err != nil {
		t.Fatalf("CreateMessage without everyone: %v", err)
	}
	if plain.MentionEveryone {
		t.Fatal("unauthorized @everyone was honored")
	}
	if len(plain.Mentions) != 1 || plain.Mentions[0].ID != ada.ID {
		t.Fatalf("plain mentions = %+v", plain.Mentions)
	}

	unknown, _, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "hello @nobody",
		Nonce:   "nonce-mention-0003",
	}, author, false)
	if err != nil {
		t.Fatalf("CreateMessage unknown mention: %v", err)
	}
	if len(unknown.Mentions) != 0 {
		t.Fatalf("unknown mentions = %+v", unknown.Mentions)
	}
}

func TestUpdateAndDeleteMessagePermissions(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)
	other := newDomainUser(t, st, "other")

	message, _, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "original",
		Nonce:   "nonce-update-0001",
	}, author, true)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}

	if _, err := community.UpdateMessage(ctx, channel.ID, message.ID, UpdateMessageInput{
		Content: stringPtr("hijack"),
	}, other, false, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign edit error = %v", err)
	}

	edited, err := community.UpdateMessage(ctx, channel.ID, message.ID, UpdateMessageInput{
		Content: stringPtr("edited"),
	}, author, false, true)
	if err != nil {
		t.Fatalf("UpdateMessage: %v", err)
	}
	if edited.Content != "edited" || edited.EditedAt == nil {
		t.Fatalf("edited = %+v", edited)
	}

	noop, err := community.UpdateMessage(ctx, channel.ID, message.ID, UpdateMessageInput{
		Content: stringPtr("edited"),
	}, author, false, true)
	if err != nil {
		t.Fatalf("no-op UpdateMessage: %v", err)
	}
	if noop.EditedAt == nil {
		t.Fatal("no-op edit did not set edited_at")
	}

	_, err = community.UpdateMessage(ctx, channel.ID, message.ID, UpdateMessageInput{
		Content: stringPtr("   "),
	}, author, false, true)
	wantDomainCode(t, err, "invalid_request")

	if _, err := community.DeleteMessage(ctx, channel.ID, message.ID, other, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign delete error = %v", err)
	}
	deleted, err := community.DeleteMessage(ctx, channel.ID, message.ID, author, false)
	if err != nil || !deleted {
		t.Fatalf("DeleteMessage = %v, %v", deleted, err)
	}
	deleted, err = community.DeleteMessage(ctx, channel.ID, message.ID, author, false)
	if err != nil || deleted {
		t.Fatalf("idempotent DeleteMessage = %v, %v", deleted, err)
	}
}

func TestGetAndListMessageValidation(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)

	message, _, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "one",
		Nonce:   "nonce-list-000001",
	}, author, true)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	got, err := community.GetMessage(ctx, channel.ID, message.ID, author.ID)
	if err != nil || got.ID != message.ID {
		t.Fatalf("GetMessage = %+v, %v", got, err)
	}
	if _, err := community.GetMessage(ctx, "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV", message.ID, author.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong channel error = %v", err)
	}
	if _, err := community.ListMessages(ctx, channel.ID, store.MessagesNewest, "", 0, author.ID); err == nil {
		t.Fatal("zero limit accepted")
	}
	if _, err := community.ListMessages(ctx, channel.ID, store.MessagesBefore, "not-a-message", 10, author.ID); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("bad cursor error = %v", err)
	}
	page, err := community.ListMessages(ctx, channel.ID, store.MessagesNewest, "", 10, author.ID)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("page = %+v, %v", page, err)
	}
}

func stringPtr(value string) *string { return &value }
