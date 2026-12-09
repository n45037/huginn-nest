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
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

type messageResponse struct {
	ID              string                `json:"id"`
	ChannelID       string                `json:"channel_id"`
	Author          userSummaryResponse   `json:"author"`
	Content         string                `json:"content"`
	Embeds          json.RawMessage       `json:"embeds"`
	Attachments     []attachmentResponse  `json:"attachments"`
	Reactions       []reactionResponse    `json:"reactions"`
	Mentions        []userSummaryResponse `json:"mentions"`
	ReplyTo         *string               `json:"reply_to"`
	MentionEveryone bool                  `json:"mention_everyone"`
	CreatedAt       string                `json:"created_at"`
	EditedAt        *string               `json:"edited_at"`
}

type reactionResponse struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Me    bool   `json:"me"`
}

type messageCreateRequest struct {
	Content       string         `json:"content"`
	Nonce         string         `json:"nonce"`
	ReplyTo       *string        `json:"reply_to"`
	Embeds        []domain.Embed `json:"embeds"`
	AttachmentIDs []string       `json:"attachment_ids"`
}

type messageUpdateRequest struct {
	Content *string        `json:"content"`
	Embeds  optionalEmbeds `json:"embeds"`
}

type optionalEmbeds struct {
	Set   bool
	Value []domain.Embed
}

func (o *optionalEmbeds) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		return errors.New("embeds must be an array")
	}
	var value []domain.Embed
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	o.Value = value
	return nil
}

func (s *server) listMessages(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	if _, err := s.requireChannelPermission(c, channelID, 0); err != nil {
		return err
	}

	limit := defaultPageLimit
	if raw := c.Query("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxPageLimit {
			return writeAPIError(c,
				fiber.StatusBadRequest,
				"invalid_request",
				"The request is invalid.",
				map[string]any{"field": "limit", "reason": "must be between 1 and 100"},
			)
		}
		limit = value
	}

	selector := store.MessagesNewest
	selectorName := ""
	cursorID := ""
	for _, candidate := range []struct {
		name     string
		selector store.MessageSelector
	}{
		{name: "before", selector: store.MessagesBefore},
		{name: "after", selector: store.MessagesAfter},
		{name: "around", selector: store.MessagesAround},
	} {
		if raw := c.Query(candidate.name); raw != "" {
			if selectorName != "" {
				return writeAPIError(c,
					fiber.StatusBadRequest,
					"invalid_request",
					"At most one of before, after, or around is allowed.",
					map[string]any{"field": "before|after|around"},
				)
			}
			selector = candidate.selector
			selectorName = candidate.name
			decoded, ok := decodeMessageCursor(raw, channelID)
			if !ok {
				return writeAPIError(c,
					fiber.StatusBadRequest,
					"invalid_cursor",
					"The cursor is invalid for this request.",
					map[string]any{"parameter": candidate.name},
				)
			}
			cursorID = decoded
		}
	}

	page, err := s.community.ListMessages(c.Context(), channelID, selector, cursorID, limit, principal.User.ID)
	if errors.Is(err, domain.ErrInvalidCursor) {
		parameter := selectorName
		if parameter == "" {
			parameter = "cursor"
		}
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_cursor",
			"The cursor is invalid for this request.",
			map[string]any{"parameter": parameter},
		)
	}
	if err != nil {
		return s.writeDomainError(c, err)
	}

	items := make([]messageResponse, 0, len(page.Items))
	for _, message := range page.Items {
		items = append(items, messageJSON(message))
	}
	info := pageInfo{}
	if len(items) > 0 {
		if page.HasOlder {
			cursor := encodeMessageCursor(channelID, page.Items[0].ID)
			info.Prev = &cursor
		}
		if page.HasNewer {
			cursor := encodeMessageCursor(channelID, page.Items[len(page.Items)-1].ID)
			info.Next = &cursor
		}
	} else if cursorID != "" {
		switch selector {
		case store.MessagesBefore:
			cursor := encodeMessageCursor(channelID, cursorID)
			info.Next = &cursor
		case store.MessagesAfter:
			cursor := encodeMessageCursor(channelID, cursorID)
			info.Prev = &cursor
		}
	}
	info.HasMore = info.Next != nil || info.Prev != nil
	return c.JSON(listResponse[messageResponse]{Items: items, Page: info})
}

func (s *server) createMessage(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	resolved, err := s.requireChannelPermission(c, channelID, permissions.SendMessages)
	if err != nil {
		return err
	}
	if allowed, retryAfter := s.messageLimit.allow(principal.User.ID); !allowed {
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfter))
		return writeAPIError(c,
			fiber.StatusTooManyRequests,
			"rate_limited",
			"Too many messages.",
			map[string]any{"retry_after": retryAfter},
		)
	}
	var request messageCreateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	message, replayed, err := s.community.CreateMessage(c.Context(), channelID, domain.CreateMessageInput{
		Content:       request.Content,
		Nonce:         request.Nonce,
		ReplyTo:       request.ReplyTo,
		Embeds:        request.Embeds,
		AttachmentIDs: request.AttachmentIDs,
	}, principal.User, resolved.Has(permissions.MentionEveryone))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	response := messageJSON(message)
	if !replayed {
		if s.retention != nil {
			s.retention.Notify()
		}
		s.publishChannelEvent(channelID, "message.create", response)
		s.notifyLuaMessage(message)
	}
	status := fiber.StatusCreated
	if replayed {
		status = fiber.StatusOK
	}
	return c.Status(status).JSON(response)
}

type typingStartEvent struct {
	ChannelID string `json:"channel_id"`
	UserID    string `json:"user_id"`
	ExpiresAt string `json:"expires_at"`
}

// sendTyping publishes a non-persistent typing.start event. The endpoint is
// deliberately advisory and rate-limited so a keystroke cannot become a
// gateway flood.
func (s *server) sendTyping(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	if _, err := s.requireChannelPermission(c, channelID, permissions.SendMessages); err != nil {
		return err
	}
	allowed, retryAfter := s.typingLimit.allow(principal.User.ID + ":" + channelID)
	if !allowed {
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfter))
		return writeAPIError(c, fiber.StatusTooManyRequests, "rate_limited", "Typing is rate limited.", map[string]any{"retry_after": retryAfter})
	}
	s.publishChannelEvent(channelID, "typing.start", typingStartEvent{
		ChannelID: channelID,
		UserID:    principal.User.ID,
		ExpiresAt: protocol.FormatTimestamp(time.Now().UTC().Add(8 * time.Second)),
	})
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) getMessage(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	if _, err := s.requireChannelPermission(c, channelID, 0); err != nil {
		return err
	}
	message, err := s.community.GetMessage(c.Context(), channelID, c.Params("message_id"), principal.User.ID)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(messageJSON(message))
}

func (s *server) updateMessage(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	resolved, err := s.requireChannelPermission(c, channelID, 0)
	if err != nil {
		return err
	}
	var request messageUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	message, err := s.community.UpdateMessage(c.Context(), channelID, c.Params("message_id"), domain.UpdateMessageInput{
		Content:   request.Content,
		EmbedsSet: request.Embeds.Set,
		Embeds:    request.Embeds.Value,
	}, principal.User, resolved.Has(permissions.ManageMessages),
		resolved.Has(permissions.MentionEveryone))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	response := messageJSON(message)
	s.publishChannelEvent(channelID, "message.update", response)
	return c.JSON(response)
}

func (s *server) deleteMessage(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	resolved, err := s.requireChannelPermission(c, channelID, 0)
	if err != nil {
		return err
	}
	deleted, err := s.community.DeleteMessage(c.Context(), channelID, c.Params("message_id"), principal.User,
		resolved.Has(permissions.ManageMessages))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	if deleted {
		s.publishChannelEvent(channelID, "message.delete", map[string]string{
			"channel_id": channelID,
			"message_id": c.Params("message_id"),
		})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) publishChannelEvent(channelID, event string, payload any) {
	if s.gateway == nil {
		return
	}
	if err := s.gateway.PublishChannel(channelID, event, payload); err != nil {
		s.logger.Warn("gateway channel publish failed",
			"event", event,
			"channel_id", channelID,
			"error", err,
		)
	}
}

func (s *server) publishGateway(event string, payload any) {
	if s.gateway == nil {
		return
	}
	if err := s.gateway.Publish(event, payload); err != nil {
		s.logger.Warn("gateway publish failed", "event", event, "error", err)
	}
}

// MessagePayload returns the REST and gateway Message representation. Keeping
// one helper prevents the two surfaces from drifting.
func MessagePayload(message store.Message) any {
	return messageJSON(message)
}

func messageJSON(message store.Message) messageResponse {
	embeds := message.Embeds
	if len(embeds) == 0 {
		embeds = json.RawMessage(`[]`)
	}
	mentions := make([]userSummaryResponse, 0, len(message.Mentions))
	for _, user := range message.Mentions {
		mentions = append(mentions, userSummaryJSON(user))
	}
	attachments := make([]attachmentResponse, 0, len(message.Attachments))
	for _, attachment := range message.Attachments {
		attachments = append(attachments, attachmentJSON(attachment))
	}
	reactions := make([]reactionResponse, 0, len(message.Reactions))
	for _, reaction := range message.Reactions {
		reactions = append(reactions, reactionResponse{
			Emoji: reaction.Emoji,
			Count: reaction.Count,
			Me:    reaction.Me,
		})
	}
	var editedAt *string
	if message.EditedAt != nil {
		value := protocol.FormatTimestamp(*message.EditedAt)
		editedAt = &value
	}
	return messageResponse{
		ID:              message.ID,
		ChannelID:       message.ChannelID,
		Author:          userSummaryJSON(message.Author),
		Content:         message.Content,
		Embeds:          embeds,
		Attachments:     attachments,
		Reactions:       reactions,
		Mentions:        mentions,
		ReplyTo:         message.ReplyTo,
		MentionEveryone: message.MentionEveryone,
		CreatedAt:       protocol.FormatTimestamp(message.CreatedAt),
		EditedAt:        editedAt,
	}
}

func userSummaryJSON(user store.User) userSummaryResponse {
	return userSummaryResponse{
		ID:          user.ID,
		DisplayName: user.DisplayName,
		AvatarURL:   user.AvatarURL,
		CreatedAt:   protocol.FormatTimestamp(user.CreatedAt),
	}
}
