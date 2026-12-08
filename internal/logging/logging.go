// Package logging builds the application logger.
package logging

import (
	"io"
	"log/slog"
	"os"
)

// New returns a slog logger configured with the requested level and format.
// Unknown formats fall back to text, which config validation prevents in
// practice.
func New(level slog.Level, format string) *slog.Logger {
	return NewWithWriter(level, format, os.Stderr)
}

// NewWithWriter is New with an explicit destination, useful in tests.
func NewWithWriter(level slog.Level, format string, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if format == "json" {
		handler = slog.NewJSONHandler(w, opts)
	} else {
		handler = slog.NewTextHandler(w, opts)
	}

	return slog.New(handler).With(slog.String("service", "nest"))
}
