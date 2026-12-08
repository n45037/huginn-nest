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

// Package permissions defines the v1 permission bitfield, the effective role
// resolver, and the role hierarchy. Handlers and the gateway boundary use the
// resolver; ForUser remains only as a fallback for servers built without one.
package permissions

// Set is an unsigned 64-bit permission bitfield. Bit values come from
// spec/docs/permissions.md and are additive in v1.
type Set uint64

// v1 permission bits.
const (
	ViewChannel     Set = 1 << 0
	SendMessages    Set = 1 << 1
	ManageMessages  Set = 1 << 2
	ManageChannels  Set = 1 << 3
	ManageRoles     Set = 1 << 4
	KickMembers     Set = 1 << 5
	BanMembers      Set = 1 << 6
	Connect         Set = 1 << 7
	Speak           Set = 1 << 8
	Stream          Set = 1 << 9
	MentionEveryone Set = 1 << 10
	Administrator   Set = 1 << 11
	MuteMembers     Set = 1 << 12
	DeafenMembers   Set = 1 << 13
)

// All is every permission bit implemented by this build.
const All = ViewChannel | SendMessages | ManageMessages | ManageChannels |
	ManageRoles | KickMembers | BanMembers | Connect | Speak | Stream |
	MentionEveryone | Administrator | MuteMembers | DeafenMembers

// DefaultMember is the legacy non-owner baseline. Production uses the seeded
// @everyone role; this constant is only a fallback for servers built without a
// resolver.
const DefaultMember = ViewChannel | SendMessages

// Has reports whether every bit in want is present.
func (s Set) Has(want Set) bool {
	return s&want == want
}

// ForUser is the fallback resolver used only when a server is constructed
// without a Resolver. Production resolves the default role, assignments, and
// channel overwrites through Resolver.
func ForUser(isOwner bool) Set {
	if isOwner {
		return All
	}
	return DefaultMember
}
