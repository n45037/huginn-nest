// Package http exposes the nest HTTP API using Fiber.
package http

import (
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/version"
)

// Options configures the HTTP server.
type Options struct {
	Name         string
	Description  string
	Logger       *slog.Logger
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
}

type server struct {
	name        string
	description string
	logger      *slog.Logger
}

// New builds the Fiber application with routes and middleware.
func New(opts Options) *fiber.App {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	s := &server{
		name:        opts.Name,
		description: opts.Description,
		logger:      logger,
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

	return app
}

// APIVersion is the REST API version served by this build.
func APIVersion() string {
	return version.APIVersion
}

type statusResponse struct {
	Status string `json:"status"`
}

func (s *server) healthz(c fiber.Ctx) error {
	return c.JSON(statusResponse{Status: "ok"})
}
