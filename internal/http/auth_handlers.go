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
	"mime"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/protocol"
)

type challengeRequest struct {
	PublicKey string `json:"public_key"`
}

type challengeResponse struct {
	NestID    string `json:"nest_id"`
	Challenge string `json:"challenge"`
	ExpiresAt string `json:"expires_at"`
}

type registerRequest struct {
	PublicKey   string `json:"public_key"`
	Challenge   string `json:"challenge"`
	Signature   string `json:"signature"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	InviteCode  string `json:"invite_code"`
}

type verifyRequest struct {
	PublicKey string `json:"public_key"`
	Challenge string `json:"challenge"`
	Signature string `json:"signature"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type logoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type userProfileResponse struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
	CreatedAt   string  `json:"created_at"`
}

type userSummaryResponse struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
	CreatedAt   string  `json:"created_at"`
}

type tokenPairResponse struct {
	TokenType        string              `json:"token_type"`
	AccessToken      string              `json:"access_token"`
	AccessExpiresAt  string              `json:"access_expires_at"`
	RefreshToken     string              `json:"refresh_token"`
	RefreshExpiresAt string              `json:"refresh_expires_at"`
	User             userSummaryResponse `json:"user"`
}

func noStore(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Next()
}

func requireJSON(c fiber.Ctx) error {
	if c.Request().Header.ContentLength() > requestBodyLimit {
		return writeAPIError(c,
			fiber.StatusRequestEntityTooLarge,
			"payload_too_large",
			"The request body is too large.",
			map[string]any{"max_bytes": requestBodyLimit},
		)
	}
	mediaType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || mediaType != "application/json" {
		return writeAPIError(c,
			fiber.StatusUnsupportedMediaType,
			"unsupported_media_type",
			"Content type must be application/json.",
			map[string]any{"accepted": []string{"application/json"}},
		)
	}
	return c.Next()
}

func (s *server) authChallenge(c fiber.Ctx) error {
	var request challengeRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}

	result, err := s.auth.Challenge(c.Context(), request.PublicKey, c.IP(), requestid.FromContext(c))
	if err != nil {
		return s.writeAuthError(c, err)
	}
	return c.JSON(challengeResponse{
		NestID:    result.NestID,
		Challenge: result.Challenge,
		ExpiresAt: protocol.FormatTimestamp(result.ExpiresAt),
	})
}

func (s *server) authRegister(c fiber.Ctx) error {
	var request registerRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}

	pair, err := s.auth.Register(c.Context(), auth.RegisterInput{
		PublicKey:   request.PublicKey,
		Challenge:   request.Challenge,
		Signature:   request.Signature,
		Username:    request.Username,
		DisplayName: request.DisplayName,
		InviteCode:  request.InviteCode,
	}, c.IP(), requestid.FromContext(c))
	if err != nil {
		return s.writeAuthError(c, err)
	}
	s.publishMemberEvent(c, "member.add", pair.User.ID)
	return c.Status(fiber.StatusCreated).JSON(tokenPair(pair))
}

func (s *server) authVerify(c fiber.Ctx) error {
	var request verifyRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}

	pair, err := s.auth.Verify(c.Context(), auth.VerifyInput{
		PublicKey: request.PublicKey,
		Challenge: request.Challenge,
		Signature: request.Signature,
	}, c.IP(), requestid.FromContext(c))
	if err != nil {
		return s.writeAuthError(c, err)
	}
	return c.JSON(tokenPair(pair))
}

func (s *server) authRefresh(c fiber.Ctx) error {
	var request refreshRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}

	pair, err := s.auth.Refresh(c.Context(), request.RefreshToken, c.IP(), requestid.FromContext(c))
	if err != nil {
		return s.writeAuthError(c, err)
	}
	return c.JSON(tokenPair(pair))
}

func (s *server) authLogout(c fiber.Ctx) error {
	var request logoutRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}

	if err := s.auth.Logout(c.Context(), request.RefreshToken, c.IP(), requestid.FromContext(c)); err != nil {
		return s.writeAuthError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

type principalContextKey struct{}

func (s *server) requireAuth(c fiber.Ctx) error {
	principal, err := s.auth.Authenticate(c.Context(), c.Get(fiber.HeaderAuthorization), requestid.FromContext(c))
	if err != nil {
		return s.writeAuthError(c, err)
	}
	c.Locals(principalContextKey{}, principal)
	return c.Next()
}

func currentPrincipal(c fiber.Ctx) auth.Principal {
	principal, _ := c.Locals(principalContextKey{}).(auth.Principal)
	return principal
}

func (s *server) currentUser(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	return c.JSON(userProfileResponse{
		ID:          principal.User.ID,
		Username:    principal.User.Username,
		DisplayName: principal.User.DisplayName,
		AvatarURL:   principal.User.AvatarURL,
		CreatedAt:   protocol.FormatTimestamp(principal.User.CreatedAt),
	})
}

func (s *server) writeAuthError(c fiber.Ctx, err error) error {
	var authErr *auth.Error
	if errors.As(err, &authErr) {
		if authErr.RetryAfter > 0 {
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(authErr.RetryAfter))
		}
		return writeAPIError(c, authErr.Status, authErr.Code, authErr.Message, authErr.Details)
	}
	s.logger.Error("auth request failed",
		"request_id", requestid.FromContext(c),
		"error", err,
	)
	return writeAPIError(c,
		fiber.StatusInternalServerError,
		"internal",
		"Internal server error.",
		nil,
	)
}

func tokenPair(pair auth.TokenPair) tokenPairResponse {
	return tokenPairResponse{
		TokenType:        "Bearer",
		AccessToken:      pair.AccessToken,
		AccessExpiresAt:  protocol.FormatTimestamp(pair.AccessExpiresAt),
		RefreshToken:     pair.RefreshToken,
		RefreshExpiresAt: protocol.FormatTimestamp(pair.RefreshExpiresAt),
		User: userSummaryResponse{
			ID:          pair.User.ID,
			DisplayName: pair.User.DisplayName,
			AvatarURL:   pair.User.AvatarURL,
			CreatedAt:   protocol.FormatTimestamp(pair.User.CreatedAt),
		},
	}
}
