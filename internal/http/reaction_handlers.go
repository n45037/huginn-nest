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
	"net/url"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/permissions"
)

type reactionEvent struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
	UserID    string `json:"user_id"`
	Emoji     string `json:"emoji"`
	Count     int    `json:"count"`
}

func (s *server) addReaction(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	if _, err := s.requireChannelPermission(c, channelID, permissions.SendMessages); err != nil {
		return err
	}
	emoji, err := decodeReactionEmoji(c.Params("emoji"))
	if err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The emoji is invalid.",
			map[string]any{"field": "emoji"},
		)
	}
	messageID := c.Params("message_id")
	count, changed, err := s.community.AddReaction(c.Context(), channelID, messageID, principal.User.ID, emoji)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	if changed {
		s.publishChannelEvent(channelID, "reaction.add", reactionEvent{
			ChannelID: channelID,
			MessageID: messageID,
			UserID:    principal.User.ID,
			Emoji:     emoji,
			Count:     count,
		})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) removeReaction(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	if _, err := s.requireChannelPermission(c, channelID, permissions.SendMessages); err != nil {
		return err
	}
	emoji, err := decodeReactionEmoji(c.Params("emoji"))
	if err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The emoji is invalid.",
			map[string]any{"field": "emoji"},
		)
	}
	messageID := c.Params("message_id")
	count, changed, err := s.community.RemoveReaction(c.Context(), channelID, messageID, principal.User.ID, emoji)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	if changed {
		s.publishChannelEvent(channelID, "reaction.remove", reactionEvent{
			ChannelID: channelID,
			MessageID: messageID,
			UserID:    principal.User.ID,
			Emoji:     emoji,
			Count:     count,
		})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func decodeReactionEmoji(raw string) (string, error) {
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "", err
	}
	return decoded, nil
}
