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
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

type profileUpdateRequest struct {
	DisplayName *string        `json:"display_name"`
	AvatarURL   nullableString `json:"avatar_url"`
}

type nestUpdateRequest struct {
	Name        *string        `json:"name"`
	Description nullableString `json:"description"`
	IconURL     nullableString `json:"icon_url"`
}

func (s *server) updateCurrentUser(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	var request profileUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	if request.DisplayName == nil && !request.AvatarURL.Set {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "At least one profile field is required.", nil)
	}

	input := store.UpdateUserProfileInput{AvatarSet: request.AvatarURL.Set, AvatarURL: request.AvatarURL.Value}
	if request.DisplayName != nil {
		name := strings.TrimSpace(*request.DisplayName)
		if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 64 {
			return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "display_name must be 1 to 64 characters.", map[string]any{"field": "display_name"})
		}
		input.DisplayName = &name
	}
	if request.AvatarURL.Set && request.AvatarURL.Value != nil && !isHTTPSURL(*request.AvatarURL.Value) {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "avatar_url must be an HTTPS URL.", map[string]any{"field": "avatar_url"})
	}

	user, err := s.profiles.UpdateUserProfile(c.Context(), principal.User.ID, input)
	if err != nil {
		return s.writeStoreError(c, err)
	}
	s.publishMemberEvent(c, "member.update", user.ID)
	return c.JSON(userProfileJSON(user))
}

func (s *server) getUserProfile(c fiber.Ctx) error {
	user, err := s.profiles.UserByID(c.Context(), c.Params("user_id"))
	if err != nil {
		return s.writeStoreError(c, err)
	}
	return c.JSON(userProfileJSON(user))
}

func (s *server) updateNest(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	if !principal.User.IsOwner {
		return fiber.ErrForbidden
	}
	var request nestUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	if request.Name == nil && !request.Description.Set && !request.IconURL.Set {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "At least one nest field is required.", nil)
	}
	input := store.UpdateNestMetadataInput{
		Description:    request.Description.Value,
		DescriptionSet: request.Description.Set,
		IconURL:        request.IconURL.Value,
		IconURLSet:     request.IconURL.Set,
	}
	if request.Name != nil {
		name := strings.TrimSpace(*request.Name)
		if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 100 {
			return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "name must be 1 to 100 characters.", map[string]any{"field": "name"})
		}
		input.Name = &name
	}
	if request.Description.Set && request.Description.Value != nil && utf8.RuneCountInString(*request.Description.Value) > 2000 {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "description must be at most 2000 characters.", map[string]any{"field": "description"})
	}
	if request.IconURL.Set && request.IconURL.Value != nil && !isHTTPSURL(*request.IconURL.Value) {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "icon_url must be an HTTPS URL.", map[string]any{"field": "icon_url"})
	}

	nest, err := s.metadata.UpdateNestMetadata(c.Context(), input)
	if err != nil {
		return s.writeStoreError(c, err)
	}
	s.name = nest.Name
	s.description = nest.Description
	s.iconURL = nest.IconURL
	return c.JSON(s.summary())
}

func (s *server) writeStoreError(c fiber.Ctx, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return fiber.ErrNotFound
	}
	s.logger.Error("profile request failed", "error", err)
	return writeAPIError(c, fiber.StatusInternalServerError, "internal", "Internal server error.", nil)
}

func userProfileJSON(user store.User) userProfileResponse {
	return userProfileResponse{
		ID:          user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		AvatarURL:   user.AvatarURL,
		CreatedAt:   protocol.FormatTimestamp(user.CreatedAt),
	}
}

func isHTTPSURL(value string) bool {
	if len(value) > 2048 {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return false
	}
	return true
}
