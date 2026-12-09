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
	"strings"

	"github.com/gofiber/fiber/v3"
)

// maxJSONBodyBytes bounds JSON request bodies. Attachments use a much larger
// multipart path and keep the global Fiber limit.
const maxJSONBodyBytes = 1 << 20

// securityHeaders applies a conservative response policy to every public
// response. HSTS is only sent when the canonical public URL is HTTPS.
func securityHeaders(publicURL string) fiber.Handler {
	https := strings.HasPrefix(strings.ToLower(publicURL), "https://")
	return func(c fiber.Ctx) error {
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		c.Set("Referrer-Policy", "no-referrer")
		c.Set("Cross-Origin-Resource-Policy", "same-origin")
		c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		c.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		if https {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		return c.Next()
	}
}

// limitJSONBody rejects oversized JSON bodies before a handler binds them.
func limitJSONBody(max int) fiber.Handler {
	return func(c fiber.Ctx) error {
		contentType := strings.ToLower(c.Get(fiber.HeaderContentType))
		if !strings.HasPrefix(contentType, fiber.MIMEApplicationJSON) {
			return c.Next()
		}
		if c.Request().Header.ContentLength() > max {
			return bodyTooLarge(c, max)
		}
		if len(c.Body()) > max {
			return bodyTooLarge(c, max)
		}
		return c.Next()
	}
}

func bodyTooLarge(c fiber.Ctx, max int) error {
	return writeAPIError(c,
		fiber.StatusRequestEntityTooLarge,
		"request_too_large",
		"The request body is too large.",
		map[string]any{"limit": max},
	)
}
