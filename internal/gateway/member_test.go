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
	"reflect"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/protocol"
)

func readSessionMessage(t *testing.T, session *Session) wsMessage {
	t.Helper()
	select {
	case raw := <-session.send:
		var message wsMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatalf("decode session message: %v", err)
		}
		return message
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a session message")
		return wsMessage{}
	}
}

func TestSelfMemberAddFreshAttachAndResume(t *testing.T) {
	authn := newFakeAuthenticator(map[string]auth.Principal{"token-a": userA})
	env := newGatewayTestEnv(t, authn, func(cfg *Config) {
		cfg.MemberLoader = func(_ context.Context, userID string) (any, error) {
			return map[string]any{
				"user": map[string]any{
					"id":           userID,
					"display_name": "Ada",
					"avatar_url":   nil,
					"created_at":   protocol.FormatTimestamp(gatewayTestNow),
				},
				"nickname":      "Ada",
				"joined_at":     protocol.FormatTimestamp(gatewayTestNow),
				"roles":         []string{},
				"timeout_until": nil,
				"is_owner":      true,
			}, nil
		}
	})

	session, err := newSession(env.hub, nil)
	if err != nil {
		t.Fatalf("newSession: %v", err)
	}
	selfMember := env.hub.loadSelfMember(userA.User.ID)
	if len(selfMember) == 0 {
		t.Fatal("self member payload is empty")
	}
	if !env.hub.attach(session, userA, "", selfMember, nil) {
		t.Fatal("attach returned false")
	}

	readyMessage := readSessionMessage(t, session)
	if readyMessage.Op != opReady {
		t.Fatalf("first op = %q, want READY", readyMessage.Op)
	}
	var ready readyData
	if err := json.Unmarshal(readyMessage.D, &ready); err != nil {
		t.Fatalf("decode READY: %v", err)
	}

	memberMessage := readSessionMessage(t, session)
	var dispatch dispatchData
	if memberMessage.Op != opDispatch {
		t.Fatalf("second op = %q, want DISPATCH", memberMessage.Op)
	}
	if err := json.Unmarshal(memberMessage.D, &dispatch); err != nil {
		t.Fatalf("decode member dispatch: %v", err)
	}
	if dispatch.Event != eventMemberAdd {
		t.Fatalf("event = %q, want %q", dispatch.Event, eventMemberAdd)
	}
	var got, want any
	if err := json.Unmarshal(dispatch.Data, &got); err != nil {
		t.Fatalf("decode member data: %v", err)
	}
	if err := json.Unmarshal(selfMember, &want); err != nil {
		t.Fatalf("decode expected member: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("member.add data = %#v, want %#v", got, want)
	}

	presenceMessage := readSessionMessage(t, session)
	if presenceMessage.Op != opDispatch {
		t.Fatalf("third op = %q, want DISPATCH", presenceMessage.Op)
	}
	if err := json.Unmarshal(presenceMessage.D, &dispatch); err != nil {
		t.Fatalf("decode presence dispatch: %v", err)
	}
	if dispatch.Event != eventPresenceUpdate {
		t.Fatalf("third event = %q, want %q", dispatch.Event, eventPresenceUpdate)
	}

	// Acknowledge the self member event, then resume. The replay must not add a
	// second self member.add from the resumed attach.
	session.ackSeq = memberMessage.Seq
	env.hub.remove(session)

	resumed, err := newSession(env.hub, nil)
	if err != nil {
		t.Fatalf("newSession resumed: %v", err)
	}
	if !env.hub.attach(resumed, userA, ready.ResumeToken, nil, nil) {
		t.Fatal("resumed attach returned false")
	}
	resumedReady := readSessionMessage(t, resumed)
	if resumedReady.Op != opReady {
		t.Fatalf("resumed first op = %q, want READY", resumedReady.Op)
	}
	var readyAgain readyData
	if err := json.Unmarshal(resumedReady.D, &readyAgain); err != nil {
		t.Fatalf("decode resumed READY: %v", err)
	}
	if !readyAgain.Resumed {
		t.Fatal("resumed READY reports resumed=false")
	}

	for {
		select {
		case raw := <-resumed.send:
			var message wsMessage
			if err := json.Unmarshal(raw, &message); err != nil {
				t.Fatalf("decode resumed message: %v", err)
			}
			if message.Op != opDispatch {
				continue
			}
			if err := json.Unmarshal(message.D, &dispatch); err != nil {
				t.Fatalf("decode resumed dispatch: %v", err)
			}
			if dispatch.Event == eventMemberAdd {
				t.Fatal("resumed session received a fresh member.add")
			}
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}
