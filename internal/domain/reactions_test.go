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
	"strings"
	"testing"
)

func TestReactionDomain(t *testing.T) {
	community, st := newTestCommunity(t)
	ctx := context.Background()
	author, channel := newMessageChannel(t, community, st)
	other := newDomainUser(t, st, "reactor")
	observer := newDomainUser(t, st, "observer")

	message, _, err := community.CreateMessage(ctx, channel.ID, CreateMessageInput{
		Content: "react to me",
		Nonce:   "nonce-reaction-domain-1",
	}, author, true)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}

	count, changed, err := community.AddReaction(ctx, channel.ID, message.ID, author.ID, "👍")
	if err != nil || count != 1 || !changed {
		t.Fatalf("first add = %d/%v/%v", count, changed, err)
	}
	count, changed, err = community.AddReaction(ctx, channel.ID, message.ID, author.ID, "👍")
	if err != nil || count != 1 || changed {
		t.Fatalf("duplicate add = %d/%v/%v", count, changed, err)
	}
	count, changed, err = community.AddReaction(ctx, channel.ID, message.ID, other.ID, "👍")
	if err != nil || count != 2 || !changed {
		t.Fatalf("second add = %d/%v/%v", count, changed, err)
	}

	loaded, err := community.GetMessage(ctx, channel.ID, message.ID, author.ID)
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if len(loaded.Reactions) != 1 {
		t.Fatalf("reactions = %+v", loaded.Reactions)
	}
	if summary := loaded.Reactions[0]; summary.Emoji != "👍" || summary.Count != 2 || !summary.Me {
		t.Fatalf("summary = %+v", summary)
	}

	observed, err := community.GetMessage(ctx, channel.ID, message.ID, observer.ID)
	if err != nil {
		t.Fatalf("GetMessage observer: %v", err)
	}
	if len(observed.Reactions) != 1 || observed.Reactions[0].Me {
		t.Fatalf("observer reactions = %+v", observed.Reactions)
	}

	count, changed, err = community.RemoveReaction(ctx, channel.ID, message.ID, author.ID, "👍")
	if err != nil || count != 1 || !changed {
		t.Fatalf("remove = %d/%v/%v", count, changed, err)
	}
	count, changed, err = community.RemoveReaction(ctx, channel.ID, message.ID, author.ID, "👍")
	if err != nil || count != 1 || changed {
		t.Fatalf("duplicate remove = %d/%v/%v", count, changed, err)
	}

	for _, emoji := range []string{"", strings.Repeat("x", 65), "\x00"} {
		if _, _, err := community.AddReaction(ctx, channel.ID, message.ID, author.ID, emoji); err == nil {
			t.Errorf("AddReaction accepted emoji %q", emoji)
		} else {
			wantDomainCode(t, err, "invalid_request")
		}
	}

	if _, _, err := community.AddReaction(ctx, channel.ID, "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV", author.ID, "👍"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message = %v, want ErrNotFound", err)
	}
}
