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

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

type roomResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Position  int    `json:"position"`
	CreatedAt string `json:"created_at"`
}

type channelResponse struct {
	ID              string  `json:"id"`
	RoomID          string  `json:"room_id"`
	Type            string  `json:"type"`
	Name            string  `json:"name"`
	Topic           *string `json:"topic"`
	Position        int     `json:"position"`
	NSFW            bool    `json:"nsfw"`
	SlowmodeSeconds int     `json:"slowmode_seconds"`
	CreatedAt       string  `json:"created_at"`
}

type roomCreateRequest struct {
	Name     string `json:"name"`
	Position *int   `json:"position"`
}

type roomUpdateRequest struct {
	Name     *string `json:"name"`
	Position *int    `json:"position"`
}

type channelCreateRequest struct {
	RoomID          string  `json:"room_id"`
	Type            string  `json:"type"`
	Name            string  `json:"name"`
	Topic           *string `json:"topic"`
	Position        *int    `json:"position"`
	NSFW            *bool   `json:"nsfw"`
	SlowmodeSeconds *int    `json:"slowmode_seconds"`
}

type channelUpdateRequest struct {
	Name            *string        `json:"name"`
	Topic           nullableString `json:"topic"`
	Position        *int           `json:"position"`
	NSFW            *bool          `json:"nsfw"`
	SlowmodeSeconds *int           `json:"slowmode_seconds"`
}

// nullableString distinguishes an omitted field from an explicit JSON null.
type nullableString struct {
	Set   bool
	Value *string
}

func (n *nullableString) UnmarshalJSON(data []byte) error {
	n.Set = true
	if string(data) == "null" {
		n.Value = nil
		return nil
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	n.Value = &value
	return nil
}

func (s *server) resolvePermissions(c fiber.Ctx, channelID string) (permissions.Set, error) {
	principal := currentPrincipal(c)
	if s.permissions == nil {
		return permissions.ForUser(principal.User.IsOwner), nil
	}
	return s.permissions.Resolve(c.Context(), principal.User.ID, principal.User.IsOwner, channelID)
}

func (s *server) requirePermission(c fiber.Ctx, bit permissions.Set) error {
	resolved, err := s.resolvePermissions(c, "")
	if err != nil {
		return err
	}
	if !resolved.Has(bit) {
		return fiber.ErrForbidden
	}
	return nil
}

// requireChannelPermission resolves channel permissions and enforces bit. A
// missing VIEW_CHANNEL always looks absent (404). bit == 0 checks visibility
// only.
func (s *server) requireChannelPermission(c fiber.Ctx, channelID string, bit permissions.Set) (permissions.Set, error) {
	resolved, err := s.resolvePermissions(c, channelID)
	if err != nil {
		return 0, err
	}
	if !resolved.Has(permissions.ViewChannel) {
		return 0, fiber.ErrNotFound
	}
	if bit != 0 && !resolved.Has(bit) {
		return 0, fiber.ErrForbidden
	}
	return resolved, nil
}

func (s *server) canViewChannel(c fiber.Ctx, channelID string) (bool, error) {
	resolved, err := s.resolvePermissions(c, channelID)
	if err != nil {
		return false, err
	}
	return resolved.Has(permissions.ViewChannel), nil
}

func (s *server) listRooms(c fiber.Ctx) error {
	offset, limit, ok := pageParams(c, "rooms")
	if !ok {
		return nil
	}
	rooms, total, err := s.community.ListRooms(c.Context(), offset, limit)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	items := make([]roomResponse, 0, len(rooms))
	for _, room := range rooms {
		items = append(items, roomJSON(room))
	}
	return c.JSON(listResponse[roomResponse]{
		Items: items,
		Page:  buildPage(offset, limit, total, "rooms"),
	})
}

func (s *server) createRoom(c fiber.Ctx) error {
	if err := s.requirePermission(c, permissions.ManageChannels); err != nil {
		return err
	}
	var request roomCreateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	room, err := s.community.CreateRoom(c.Context(), domain.CreateRoomInput{
		Name:     request.Name,
		Position: request.Position,
	})
	if err != nil {
		return s.writeDomainError(c, err)
	}
	response := roomJSON(room)
	s.publishGateway("room.create", response)
	return c.Status(fiber.StatusCreated).JSON(response)
}

func (s *server) getRoom(c fiber.Ctx) error {
	room, err := s.community.GetRoom(c.Context(), c.Params("room_id"))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(roomJSON(room))
}

func (s *server) updateRoom(c fiber.Ctx) error {
	if err := s.requirePermission(c, permissions.ManageChannels); err != nil {
		return err
	}
	var request roomUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	room, err := s.community.UpdateRoom(c.Context(), c.Params("room_id"), domain.UpdateRoomInput{
		Name:     request.Name,
		Position: request.Position,
	})
	if err != nil {
		return s.writeDomainError(c, err)
	}
	response := roomJSON(room)
	s.publishGateway("room.update", response)
	return c.JSON(response)
}

func (s *server) deleteRoom(c fiber.Ctx) error {
	if err := s.requirePermission(c, permissions.ManageChannels); err != nil {
		return err
	}
	roomID := c.Params("room_id")
	if err := s.community.DeleteRoom(c.Context(), roomID); err != nil {
		return s.writeDomainError(c, err)
	}
	s.publishGateway("room.delete", map[string]string{"room_id": roomID})
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) listChannels(c fiber.Ctx) error {
	roomID := c.Query("room_id")
	scope := channelsScope(roomID)
	offset, limit, ok := pageParams(c, scope)
	if !ok {
		return nil
	}
	channels, err := s.community.ListAllChannels(c.Context(), roomID)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	visible := make([]store.Channel, 0, len(channels))
	for _, channel := range channels {
		allowed, err := s.canViewChannel(c, channel.ID)
		if err != nil {
			return err
		}
		if allowed {
			visible = append(visible, channel)
		}
	}

	total := int64(len(visible))
	start := offset
	if start > len(visible) {
		start = len(visible)
	}
	end := start + limit
	if end > len(visible) {
		end = len(visible)
	}
	items := make([]channelResponse, 0, end-start)
	for _, channel := range visible[start:end] {
		items = append(items, channelJSON(channel))
	}
	return c.JSON(listResponse[channelResponse]{
		Items: items,
		Page:  buildPage(offset, limit, total, scope),
	})
}

func (s *server) createChannel(c fiber.Ctx) error {
	if err := s.requirePermission(c, permissions.ManageChannels); err != nil {
		return err
	}
	var request channelCreateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	channel, err := s.community.CreateChannel(c.Context(), domain.CreateChannelInput{
		RoomID:          request.RoomID,
		Type:            request.Type,
		Name:            request.Name,
		Topic:           request.Topic,
		Position:        request.Position,
		NSFW:            request.NSFW,
		SlowmodeSeconds: request.SlowmodeSeconds,
	})
	if err != nil {
		return s.writeDomainError(c, err)
	}
	response := channelJSON(channel)
	s.publishChannelEvent(channel.ID, "channel.create", response)
	return c.Status(fiber.StatusCreated).JSON(response)
}

func (s *server) getChannel(c fiber.Ctx) error {
	if _, err := s.requireChannelPermission(c, c.Params("channel_id"), 0); err != nil {
		return err
	}
	channel, err := s.community.GetChannel(c.Context(), c.Params("channel_id"))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(channelJSON(channel))
}

func (s *server) updateChannel(c fiber.Ctx) error {
	if err := s.requirePermission(c, permissions.ManageChannels); err != nil {
		return err
	}
	var request channelUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	channel, err := s.community.UpdateChannel(c.Context(), c.Params("channel_id"), domain.UpdateChannelInput{
		Name:            request.Name,
		TopicSet:        request.Topic.Set,
		Topic:           request.Topic.Value,
		Position:        request.Position,
		NSFW:            request.NSFW,
		SlowmodeSeconds: request.SlowmodeSeconds,
	})
	if err != nil {
		return s.writeDomainError(c, err)
	}
	response := channelJSON(channel)
	s.publishChannelEvent(channel.ID, "channel.update", response)
	return c.JSON(response)
}

func (s *server) deleteChannel(c fiber.Ctx) error {
	if err := s.requirePermission(c, permissions.ManageChannels); err != nil {
		return err
	}
	channelID := c.Params("channel_id")
	channel, err := s.community.GetChannel(c.Context(), channelID)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	// Publish before the delete so the channel audience check still resolves.
	s.publishChannelEvent(channelID, "channel.delete", map[string]string{
		"channel_id": channelID,
		"room_id":    channel.RoomID,
	})
	if err := s.community.DeleteChannel(c.Context(), channelID); err != nil {
		return s.writeDomainError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) writeDomainError(c fiber.Ctx, err error) error {
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		if domainErr.RetryAfter > 0 {
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(domainErr.RetryAfter))
		}
		return writeAPIError(c, domainErr.Status, domainErr.Code, domainErr.Message, domainErr.Details)
	}
	s.logger.Error("community request failed",
		"request_id", requestid.FromContext(c),
		"error", err,
	)
	return writeAPIError(c, fiber.StatusInternalServerError, "internal", "Internal server error.", nil)
}

func roomJSON(room store.Room) roomResponse {
	return roomResponse{
		ID:        room.ID,
		Name:      room.Name,
		Position:  room.Position,
		CreatedAt: protocol.FormatTimestamp(room.CreatedAt),
	}
}

func channelJSON(channel store.Channel) channelResponse {
	return channelResponse{
		ID:              channel.ID,
		RoomID:          channel.RoomID,
		Type:            channel.Type,
		Name:            channel.Name,
		Topic:           channel.Topic,
		Position:        channel.Position,
		NSFW:            channel.NSFW,
		SlowmodeSeconds: channel.SlowmodeSeconds,
		CreatedAt:       protocol.FormatTimestamp(channel.CreatedAt),
	}
}
