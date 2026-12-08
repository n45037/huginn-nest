package http

import (
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"
)

// requestLogger logs one structured line per request without bodies, query
// strings, tokens, or IP addresses. IP logging waits for a retention policy.
func requestLogger(logger *slog.Logger) fiber.Handler {
	return func(c fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		duration := time.Since(start)

		status := c.Response().StatusCode()
		if err != nil {
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				status = fiberErr.Code
			} else {
				status = fiber.StatusInternalServerError
			}
		}

		path := c.Path()
		if route := c.Route(); route != nil && route.Path != "" {
			path = route.Path
		}

		attrs := []any{
			"request_id", requestid.FromContext(c),
			"method", c.Method(),
			"path", path,
			"status", status,
			"duration_ms", float64(duration.Microseconds()) / 1000,
		}

		if err != nil && status >= fiber.StatusInternalServerError {
			logger.Error("request completed with error",
				append(attrs, "error", err)...,
			)
			return err
		}
		logger.Info("request", attrs...)
		return err
	}
}
