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
	"time"

	"github.com/gofiber/fiber/v3"
)

func (s *server) observeMetrics() fiber.Handler {
	return func(c fiber.Ctx) error {
		start := time.Now()
		s.metrics.InFlight(1)
		defer func() {
			s.metrics.InFlight(-1)
			s.metrics.ObserveHTTP(
				c.Method(),
				c.Route().Path,
				c.Response().StatusCode(),
				time.Since(start),
			)
		}()
		return c.Next()
	}
}
