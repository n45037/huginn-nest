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

// Package http exposes the nest HTTP API using Fiber.
package http

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/version"
)

const (
	// APIVersion is the REST API version served under /api/.
	APIVersion = version.APIVersion
	// GatewayVersion is the WebSocket gateway version.
	GatewayVersion = version.GatewayVersion
)

// Draft limits until the protocol repository pins them. They are advertised in
// the well-known document and enforced when the corresponding features land.
const (
	draftMaxMessageLength   = 4000
	draftMaxAttachmentBytes = 25 * 1024 * 1024
	draftMaxChannels        = 500
)

// Pinger reports whether the backing store is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Options configures the HTTP server.
type Options struct {
	NestID      string
	Name        string
	Description string
	PublicKey   string
	Version     string
	Logger      *slog.Logger
	Store       Pinger

	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
	ReadyTimeout time.Duration
}

type server struct {
	nestID       string
	name         string
	description  string
	publicKey    string
	version      string
	logger       *slog.Logger
	store        Pinger
	readyTimeout time.Duration
}

// New builds the Fiber application with routes and middleware.
func New(opts Options) *fiber.App {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	readyTimeout := opts.ReadyTimeout
	if readyTimeout <= 0 {
		readyTimeout = 2 * time.Second
	}
	nestVersion := opts.Version
	if nestVersion == "" {
		nestVersion = version.Version
	}

	s := &server{
		nestID:       opts.NestID,
		name:         opts.Name,
		description:  opts.Description,
		publicKey:    opts.PublicKey,
		version:      nestVersion,
		logger:       logger,
		store:        opts.Store,
		readyTimeout: readyTimeout,
	}

	app := fiber.New(fiber.Config{
		AppName:      opts.Name,
		ReadTimeout:  opts.ReadTimeout,
		WriteTimeout: opts.WriteTimeout,
		IdleTimeout:  opts.IdleTimeout,
		BodyLimit:    1 << 20,
		ErrorHandler: errorHandler(logger),
	})

	app.Use(requestid.New())
	app.Use(requestLogger(logger))
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(c fiber.Ctx, recovered any) {
			logger.Error("panic recovered",
				"request_id", requestid.FromContext(c),
				"panic", recovered,
				"stack", string(debug.Stack()),
			)
		},
	}))

	app.Get("/healthz", s.healthz)
	app.Get("/readyz", s.readyz)
	app.Get("/.well-known/huginn-nest.json", s.wellKnown)
	app.Get("/api/v1/nest", s.nestInfo)

	return app
}

type statusResponse struct {
	Status string `json:"status"`
}

func (s *server) healthz(c fiber.Ctx) error {
	return c.JSON(statusResponse{Status: "ok"})
}

func (s *server) readyz(c fiber.Ctx) error {
	if s.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(statusResponse{Status: "unavailable"})
	}

	ctx, cancel := context.WithTimeout(c.Context(), s.readyTimeout)
	defer cancel()

	if err := s.store.Ping(ctx); err != nil {
		s.logger.Warn("readiness check failed",
			"request_id", requestid.FromContext(c),
			"error", err,
		)
		return c.Status(fiber.StatusServiceUnavailable).JSON(statusResponse{Status: "unavailable"})
	}
	return c.JSON(statusResponse{Status: "ready"})
}

// The well-known and /api/v1/nest shapes are provisional drafts: the protocol
// repository has not published the nest OpenAPI document yet. Only fields named
// in docs/PLAN.md section 6 are emitted.

type versionSet struct {
	Versions []string `json:"versions"`
}

type nestFeatures struct {
	Text        bool `json:"text"`
	Voice       bool `json:"voice"`
	Video       bool `json:"video"`
	Attachments bool `json:"attachments"`
	Lua         bool `json:"lua"`
	Retention   bool `json:"retention"`
}

type nestLimits struct {
	MessageLength   int   `json:"message_length"`
	AttachmentBytes int64 `json:"attachment_bytes"`
	Channels        int   `json:"channels"`
}

type nestDocument struct {
	NestID      string       `json:"nest_id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Icon        *string      `json:"icon"`
	Version     string       `json:"version"`
	API         versionSet   `json:"api"`
	Gateway     versionSet   `json:"gateway"`
	Features    nestFeatures `json:"features"`
	Limits      nestLimits   `json:"limits"`
	PublicKey   string       `json:"public_key"`
}

// featuresForBuild reports capabilities implemented by this build. Update the
// flags as chunks land.
func featuresForBuild() nestFeatures {
	return nestFeatures{
		Text:        false,
		Voice:       false,
		Video:       false,
		Attachments: false,
		Lua:         false,
		Retention:   false,
	}
}

func (s *server) document() nestDocument {
	return nestDocument{
		NestID:      s.nestID,
		Name:        s.name,
		Description: s.description,
		Icon:        nil,
		Version:     s.version,
		API:         versionSet{Versions: []string{APIVersion}},
		Gateway:     versionSet{Versions: []string{GatewayVersion}},
		Features:    featuresForBuild(),
		Limits: nestLimits{
			MessageLength:   draftMaxMessageLength,
			AttachmentBytes: draftMaxAttachmentBytes,
			Channels:        draftMaxChannels,
		},
		PublicKey: s.publicKey,
	}
}

func (s *server) wellKnown(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	return c.JSON(s.document())
}

func (s *server) nestInfo(c fiber.Ctx) error {
	return c.JSON(s.document())
}
