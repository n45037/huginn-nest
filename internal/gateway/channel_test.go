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

package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/auth"
)

type fakeChannelAuthorizer struct {
	mu      sync.Mutex
	allowed map[string]map[string]bool
}

const eventMessageCreate = "message.create"

func newFakeChannelAuthorizer() *fakeChannelAuthorizer {
	return &fakeChannelAuthorizer{allowed: make(map[string]map[string]bool)}
}

func (f *fakeChannelAuthorizer) allow(userID, channelID string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.allowed[userID] == nil {
		f.allowed[userID] = make(map[string]bool)
	}
	f.allowed[userID][channelID] = ok
}

func (f *fakeChannelAuthorizer) CanViewChannel(_ context.Context, userID string, _ bool, channelID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.allowed[userID][channelID], nil
}

func (f *fakeChannelAuthorizer) ViewableChannels(_ context.Context, userID string, _ bool) (map[string]struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	viewable := make(map[string]struct{})
	for channelID, ok := range f.allowed[userID] {
		if ok {
			viewable[channelID] = struct{}{}
		}
	}
	return viewable, nil
}

func TestPublishChannelAudience(t *testing.T) {
	authorizer := newFakeChannelAuthorizer()
	authorizer.allow(userA.User.ID, "chn_visible", true)
	authorizer.allow(userB.User.ID, "chn_visible", false)
	authn := newFakeAuthenticator(map[string]auth.Principal{
		"token-a": userA,
		"token-b": userB,
	})
	env := newGatewayTestEnv(t, authn, func(cfg *Config) {
		cfg.ChannelAuthorizer = authorizer
	})

	sessionA, err := newSession(env.hub, nil)
	if err != nil {
		t.Fatalf("newSession A: %v", err)
	}
	sessionB, err := newSession(env.hub, nil)
	if err != nil {
		t.Fatalf("newSession B: %v", err)
	}
	if !env.hub.attach(sessionA, userA, "", nil, map[string]struct{}{"chn_visible": {}}) {
		t.Fatal("attach A false")
	}
	if !env.hub.attach(sessionB, userB, "", nil, map[string]struct{}{}) {
		t.Fatal("attach B false")
	}

	if err := env.hub.PublishChannel("chn_visible", "message.create", map[string]string{
		"channel_id": "chn_visible",
	}); err != nil {
		t.Fatalf("PublishChannel: %v", err)
	}

	if !streamHasEvent(env.hub.users[userA.User.ID], eventMessageCreate, "chn_visible") {
		t.Fatal("user A did not receive the visible channel event")
	}
	if streamHasEvent(env.hub.users[userB.User.ID], eventMessageCreate, "chn_visible") {
		t.Fatal("user B received a hidden channel event")
	}
	if env.hub.users[userB.User.ID].seq == 0 {
		t.Fatal("user B should still receive presence events")
	}
}

func TestReplayFiltersHiddenChannels(t *testing.T) {
	authorizer := newFakeChannelAuthorizer()
	authorizer.allow(userA.User.ID, "chn_visible", true)
	authorizer.allow(userA.User.ID, "chn_hidden", true)
	authn := newFakeAuthenticator(map[string]auth.Principal{"token-a": userA})
	env := newGatewayTestEnv(t, authn, func(cfg *Config) {
		cfg.ChannelAuthorizer = authorizer
	})

	session, err := newSession(env.hub, nil)
	if err != nil {
		t.Fatalf("newSession: %v", err)
	}
	viewable, _ := authorizer.ViewableChannels(context.Background(), userA.User.ID, false)
	if !env.hub.attach(session, userA, "", nil, viewable) {
		t.Fatal("attach false")
	}
	readyMessage := readSessionMessage(t, session)
	if readyMessage.Op != opReady {
		t.Fatalf("first op = %q, want READY", readyMessage.Op)
	}
	var ready readyData
	if err := json.Unmarshal(readyMessage.D, &ready); err != nil {
		t.Fatalf("decode READY: %v", err)
	}

	if err := env.hub.PublishChannel("chn_visible", eventMessageCreate, map[string]string{"channel_id": "chn_visible"}); err != nil {
		t.Fatalf("publish visible: %v", err)
	}
	if err := env.hub.PublishChannel("chn_hidden", eventMessageCreate, map[string]string{"channel_id": "chn_hidden"}); err != nil {
		t.Fatalf("publish hidden: %v", err)
	}

	authorizer.allow(userA.User.ID, "chn_hidden", false)
	env.hub.remove(session)
	viewable, _ = authorizer.ViewableChannels(context.Background(), userA.User.ID, false)

	resumed, err := newSession(env.hub, nil)
	if err != nil {
		t.Fatalf("newSession resumed: %v", err)
	}
	if !env.hub.attach(resumed, userA, ready.ResumeToken, nil, viewable) {
		t.Fatal("resumed attach false")
	}
	resumedReady := readSessionMessage(t, resumed)
	if resumedReady.Op != opReady {
		t.Fatalf("resumed first op = %q, want READY", resumedReady.Op)
	}
	var again readyData
	if err := json.Unmarshal(resumedReady.D, &again); err != nil {
		t.Fatalf("decode resumed READY: %v", err)
	}
	if !again.Resumed {
		t.Fatal("resumed READY reports resumed=false")
	}

	sawVisible := false
	for {
		select {
		case raw := <-resumed.send:
			var message wsMessage
			if err := json.Unmarshal(raw, &message); err != nil {
				t.Fatalf("decode replay: %v", err)
			}
			if message.Op != opDispatch {
				continue
			}
			var dispatch dispatchData
			if err := json.Unmarshal(message.D, &dispatch); err != nil {
				t.Fatalf("decode dispatch: %v", err)
			}
			if dispatch.Event != eventMessageCreate {
				continue
			}
			var data map[string]string
			if err := json.Unmarshal(dispatch.Data, &data); err != nil {
				t.Fatalf("decode message data: %v", err)
			}
			switch data["channel_id"] {
			case "chn_hidden":
				t.Fatal("replay delivered a hidden channel event")
			case "chn_visible":
				sawVisible = true
			}
		case <-time.After(50 * time.Millisecond):
			if !sawVisible {
				t.Fatal("replay did not deliver the visible channel event")
			}
			return
		}
	}
}

func streamHasEvent(stream *userStream, event, channelID string) bool {
	if stream == nil {
		return false
	}
	for _, buffered := range stream.events {
		if buffered.Name == event && buffered.ChannelID == channelID {
			return true
		}
	}
	return false
}
