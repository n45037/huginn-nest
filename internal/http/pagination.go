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
	"encoding/base64"
	"encoding/json"
	"strconv"

	"github.com/gofiber/fiber/v3"
)

const (
	defaultPageLimit = 50
	maxPageLimit     = 100
	maxCursorLength  = 2048
)

type pageInfo struct {
	Next    *string `json:"next"`
	Prev    *string `json:"prev"`
	HasMore bool    `json:"has_more"`
}

type listResponse[T any] struct {
	Items []T      `json:"items"`
	Page  pageInfo `json:"page"`
}

type cursorPayload struct {
	Offset int    `json:"o"`
	Scope  string `json:"s"`
}

func encodeCursor(offset int, scope string) string {
	raw, _ := json.Marshal(cursorPayload{Offset: offset, Scope: scope})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(raw, scope string) (int, bool) {
	if len(raw) == 0 || len(raw) > maxCursorLength {
		return 0, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, false
	}
	var payload cursorPayload
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return 0, false
	}
	if payload.Scope != scope || payload.Offset < 0 {
		return 0, false
	}
	return payload.Offset, true
}

// pageParams parses limit/cursor and writes the protocol error on failure.
func pageParams(c fiber.Ctx, scope string) (int, int, bool) {
	limit := defaultPageLimit
	if raw := c.Query("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxPageLimit {
			_ = writeAPIError(c,
				fiber.StatusBadRequest,
				"invalid_request",
				"The request is invalid.",
				map[string]any{"field": "limit", "reason": "must be between 1 and 100"},
			)
			return 0, 0, false
		}
		limit = value
	}

	offset := 0
	if raw := c.Query("cursor"); raw != "" {
		value, ok := decodeCursor(raw, scope)
		if !ok {
			_ = writeAPIError(c,
				fiber.StatusBadRequest,
				"invalid_cursor",
				"The cursor is invalid for this request.",
				map[string]any{"parameter": "cursor"},
			)
			return 0, 0, false
		}
		offset = value
	}
	return offset, limit, true
}

func buildPage(offset, limit int, total int64, scope string) pageInfo {
	var next, prev *string
	if int64(offset+limit) < total {
		value := encodeCursor(offset+limit, scope)
		next = &value
	}
	if offset > 0 {
		prevOffset := offset - limit
		if prevOffset < 0 {
			prevOffset = 0
		}
		value := encodeCursor(prevOffset, scope)
		prev = &value
	}
	return pageInfo{Next: next, Prev: prev, HasMore: next != nil || prev != nil}
}

func channelsScope(roomID string) string {
	if roomID == "" {
		return "channels"
	}
	return "channels:" + roomID
}
