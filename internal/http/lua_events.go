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

package http

import (
	"github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

func (s *server) notifyLuaMessage(message store.Message) {
	if s.lua == nil {
		return
	}
	event := lua.MessageEvent{
		ID:         message.ID,
		ChannelID:  message.ChannelID,
		AuthorID:   message.AuthorID,
		AuthorName: message.Author.DisplayName,
		Content:    message.Content,
		ReplyTo:    message.ReplyTo,
		CreatedAt:  protocol.FormatTimestamp(message.CreatedAt),
	}
	if message.EditedAt != nil {
		value := protocol.FormatTimestamp(*message.EditedAt)
		event.EditedAt = &value
	}
	s.lua.NotifyMessage(event)
}

func (s *server) notifyLuaMember(member store.Member) {
	if s.lua == nil {
		return
	}
	roles := member.Roles
	if roles == nil {
		roles = []string{}
	}
	s.lua.NotifyMemberJoin(lua.MemberEvent{
		UserID:      member.ID,
		DisplayName: member.DisplayName,
		Nickname:    member.Nickname,
		JoinedAt:    protocol.FormatTimestamp(member.CreatedAt),
		IsOwner:     member.IsOwner,
		Roles:       roles,
	})
}
