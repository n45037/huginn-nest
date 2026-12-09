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

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/retention"
)

type retentionSettingsResponse struct {
	Enabled         bool `json:"enabled"`
	MaxMessages     int  `json:"max_messages"`
	BatchSize       int  `json:"batch_size"`
	CheckIntervalMS int  `json:"check_interval_ms"`
}

type retentionStatusResponse struct {
	Settings         retentionSettingsResponse `json:"settings"`
	MessageCount     int64                     `json:"message_count"`
	LastEvictedAt    *string                   `json:"last_evicted_at"`
	LastReconciledAt *string                   `json:"last_reconciled_at"`
}

type retentionUpdateRequest struct {
	Enabled         *bool `json:"enabled"`
	MaxMessages     *int  `json:"max_messages"`
	BatchSize       *int  `json:"batch_size"`
	CheckIntervalMS *int  `json:"check_interval_ms"`
}

func (s *server) requireOwner(c fiber.Ctx) error {
	if !currentPrincipal(c).User.IsOwner {
		return fiber.ErrForbidden
	}
	return nil
}

func (s *server) getRetention(c fiber.Ctx) error {
	if err := s.requireOwner(c); err != nil {
		return err
	}
	status, err := s.retention.Status(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(retentionStatusJSON(status))
}

func (s *server) updateRetention(c fiber.Ctx) error {
	if err := s.requireOwner(c); err != nil {
		return err
	}
	var request retentionUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c, fiber.StatusBadRequest, "invalid_request", "The request body is invalid.", nil)
	}
	status, err := s.retention.Update(c.Context(), retention.Update{
		Enabled:         request.Enabled,
		MaxMessages:     request.MaxMessages,
		BatchSize:       request.BatchSize,
		CheckIntervalMS: request.CheckIntervalMS,
	})
	if err != nil {
		var fieldErr *retention.FieldError
		if errors.As(err, &fieldErr) {
			return writeAPIError(c,
				fiber.StatusBadRequest,
				"invalid_request",
				"The request is invalid.",
				map[string]any{"field": fieldErr.Field, "reason": fieldErr.Reason},
			)
		}
		return err
	}
	return c.JSON(retentionStatusJSON(status))
}

func retentionStatusJSON(status retention.Status) retentionStatusResponse {
	var lastEvicted, lastReconciled *string
	if status.LastEvictedAt != nil {
		value := protocol.FormatTimestamp(*status.LastEvictedAt)
		lastEvicted = &value
	}
	if status.LastReconciledAt != nil {
		value := protocol.FormatTimestamp(*status.LastReconciledAt)
		lastReconciled = &value
	}
	return retentionStatusResponse{
		Settings: retentionSettingsResponse{
			Enabled:         status.Settings.Enabled,
			MaxMessages:     status.Settings.MaxMessages,
			BatchSize:       status.Settings.BatchSize,
			CheckIntervalMS: status.Settings.CheckIntervalMS,
		},
		MessageCount:     status.MessageCount,
		LastEvictedAt:    lastEvicted,
		LastReconciledAt: lastReconciled,
	}
}
