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
	"context"
	"encoding/json"
	"mime"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/media"
)

// VoiceService is the media surface the HTTP layer needs. The concrete
// implementation is *media.Service; tests may substitute a fake.
type VoiceService interface {
	Enabled() bool
	VideoEnabled() bool
	Roster(ctx context.Context, userID string, isOwner bool, channelID string) (media.Roster, error)
	Join(ctx context.Context, userID string, isOwner bool, familyID, channelID string, request media.JoinRequest) (media.Session, bool, error)
	Update(ctx context.Context, userID string, isOwner bool, channelID string, request media.UpdateRequest) (media.Session, error)
	Leave(ctx context.Context, userID string, isOwner bool, channelID string) (bool, error)
	Moderate(ctx context.Context, actorID string, actorIsOwner bool, channelID, targetID string, request media.ModerationRequest) (media.VoiceState, error)
}

func (s *server) voiceRoster(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	roster, err := s.voice.Roster(c.Context(), principal.User.ID, principal.User.IsOwner, c.Params("channel_id"))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(roster)
}

func (s *server) voiceJoin(c fiber.Ctx) error {
	var request media.JoinRequest
	raw := c.Body()
	if len(raw) > 0 {
		mediaType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
		if err != nil || mediaType != "application/json" {
			return writeAPIError(c,
				fiber.StatusUnsupportedMediaType,
				"unsupported_media_type",
				"Content type must be application/json.",
				map[string]any{"accepted": []string{"application/json"}},
			)
		}
		if err := json.Unmarshal(raw, &request); err != nil {
			return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
		}
	}

	principal := currentPrincipal(c)
	session, created, err := s.voice.Join(
		c.Context(),
		principal.User.ID,
		principal.User.IsOwner,
		principal.FamilyID,
		c.Params("channel_id"),
		request,
	)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}
	return c.Status(status).JSON(session)
}

func (s *server) voiceUpdate(c fiber.Ctx) error {
	var request media.UpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	principal := currentPrincipal(c)
	session, err := s.voice.Update(c.Context(), principal.User.ID, principal.User.IsOwner, c.Params("channel_id"), request)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(session)
}

func (s *server) voiceLeave(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	if _, err := s.voice.Leave(c.Context(), principal.User.ID, principal.User.IsOwner, c.Params("channel_id")); err != nil {
		return s.writeDomainError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) voiceModerate(c fiber.Ctx) error {
	var request media.ModerationRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	principal := currentPrincipal(c)
	state, err := s.voice.Moderate(
		c.Context(),
		principal.User.ID,
		principal.User.IsOwner,
		c.Params("channel_id"),
		c.Params("user_id"),
		request,
	)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(state)
}
