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

package permissions

import "testing"

func TestBitValuesMatchProtocol(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		bit  Set
		want uint64
	}{
		{name: "VIEW_CHANNEL", bit: ViewChannel, want: 1},
		{name: "SEND_MESSAGES", bit: SendMessages, want: 2},
		{name: "MANAGE_MESSAGES", bit: ManageMessages, want: 4},
		{name: "MANAGE_CHANNELS", bit: ManageChannels, want: 8},
		{name: "MANAGE_ROLES", bit: ManageRoles, want: 16},
		{name: "KICK_MEMBERS", bit: KickMembers, want: 32},
		{name: "BAN_MEMBERS", bit: BanMembers, want: 64},
		{name: "CONNECT", bit: Connect, want: 128},
		{name: "SPEAK", bit: Speak, want: 256},
		{name: "STREAM", bit: Stream, want: 512},
		{name: "MENTION_EVERYONE", bit: MentionEveryone, want: 1024},
		{name: "ADMINISTRATOR", bit: Administrator, want: 2048},
		{name: "MUTE_MEMBERS", bit: MuteMembers, want: 4096},
		{name: "DEAFEN_MEMBERS", bit: DeafenMembers, want: 8192},
	}
	for _, tt := range tests {
		if uint64(tt.bit) != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.bit, tt.want)
		}
	}
	if uint64(All) != (1<<14)-1 {
		t.Errorf("All = %d, want every bit 0..13", All)
	}
}

func TestForUser(t *testing.T) {
	t.Parallel()

	owner := ForUser(true)
	if !owner.Has(ManageChannels) || !owner.Has(Administrator) || !owner.Has(ViewChannel) {
		t.Errorf("owner permissions = %d, want all", owner)
	}

	member := ForUser(false)
	if !member.Has(ViewChannel) || !member.Has(SendMessages) {
		t.Errorf("member permissions = %d, want VIEW_CHANNEL and SEND_MESSAGES", member)
	}
	if member.Has(ManageChannels) || member.Has(Administrator) {
		t.Errorf("member permissions = %d, want no manage bits", member)
	}
}

func TestHasRequiresEveryBit(t *testing.T) {
	t.Parallel()

	set := ViewChannel | ManageChannels
	if !set.Has(ViewChannel) || !set.Has(ManageChannels) {
		t.Fatal("expected bits to be present")
	}
	if set.Has(ViewChannel | Administrator) {
		t.Fatal("Has returned true for a partially missing set")
	}
}
