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

// Package admin serves the private metrics and pprof listener. It is separate
// from the public API listener and is disabled by default.
package admin

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/pprof"
	"runtime/debug"
	"strings"

	"github.com/gofiber/fiber/v3"
	fiberrecover "github.com/gofiber/fiber/v3/middleware/recover"

	"github.com/huginn/huginn-nest/internal/flock"
	"github.com/huginn/huginn-nest/internal/metrics"
)

// Options configures the admin app.
type Options struct {
	Token     string
	Pprof     bool
	Metrics   *metrics.Metrics
	Logger    *slog.Logger
	Flock     *flock.Service
	NestID    string
	PublicURL string
}

// New builds the admin Fiber app.
func New(opts Options) *fiber.App {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	app := fiber.New(fiber.Config{
		AppName: "huginn-nest-admin",
		ErrorHandler: func(c fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				code = fiberErr.Code
			}
			return c.Status(code).JSON(fiber.Map{"error": "admin request failed"})
		},
	})
	app.Use(fiberrecover.New(fiberrecover.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(_ fiber.Ctx, recovered any) {
			logger.Error("admin panic recovered", "panic", recovered, "stack", string(debug.Stack()))
		},
	}))
	if opts.Flock != nil {
		app.Get("/flock", func(c fiber.Ctx) error {
			c.Set(fiber.HeaderCacheControl, "no-store")
			c.Set(fiber.HeaderContentSecurityPolicy, "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
			return c.Type("html").SendString(flockPage(opts.NestID, opts.PublicURL))
		})
	}
	if opts.Token != "" {
		app.Use(bearerToken(opts.Token))
	}
	if opts.Flock != nil {
		handlers := flockHandlers{service: opts.Flock}
		app.Get("/flock/status", handlers.status)
		app.Post("/flock/register", requireJSONBody, handlers.register)
		app.Post("/flock/update", requireJSONBody, handlers.update)
		app.Post("/flock/delete", requireJSONBody, handlers.delete)
	}

	app.Get("/healthz", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok"})
	})
	if opts.Metrics != nil {
		app.Get("/metrics", opts.Metrics.Handler())
	}
	if opts.Pprof {
		app.Get("/debug/pprof", pprofHandler(http.HandlerFunc(pprof.Index)))
		app.All("/debug/pprof/*", pprofHandler(http.HandlerFunc(pprof.Index)))
		app.Get("/debug/pprof/cmdline", pprofHandler(http.HandlerFunc(pprof.Cmdline)))
		app.Get("/debug/pprof/profile", pprofHandler(http.HandlerFunc(pprof.Profile)))
		app.All("/debug/pprof/symbol", pprofHandler(http.HandlerFunc(pprof.Symbol)))
		app.Get("/debug/pprof/trace", pprofHandler(http.HandlerFunc(pprof.Trace)))
	}
	return app
}

func bearerToken(want string) fiber.Handler {
	return func(c fiber.Ctx) error {
		header := c.Get(fiber.HeaderAuthorization)
		const prefix = "Bearer "
		if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		got := header[len(prefix):]
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		return c.Next()
	}
}

func pprofHandler(handler http.Handler) fiber.Handler {
	return func(c fiber.Ctx) error {
		request := httptest.NewRequestWithContext(context.Background(), c.Method(), c.OriginalURL(), bytes.NewReader(c.Body()))
		for key, values := range c.GetReqHeaders() {
			for _, value := range values {
				request.Header.Add(key, value)
			}
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		for key, values := range recorder.Header() {
			for _, value := range values {
				c.Set(key, value)
			}
		}
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Status(recorder.Code).Send(recorder.Body.Bytes())
	}
}
