package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/config"
	nesthttp "github.com/huginn/huginn-nest/internal/http"
	"github.com/huginn/huginn-nest/internal/logging"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/internal/version"
	"github.com/huginn/huginn-nest/migrations"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("nest", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	rest := fs.Args()
	command := "serve"
	if len(rest) > 0 {
		command = rest[0]
		if len(rest) > 1 {
			fmt.Fprintf(os.Stderr, "nest: unexpected arguments: %v\n", rest[1:])
			return 2
		}
	}

	if command == "version" {
		if _, err := fmt.Fprintln(os.Stdout, version.Version); err != nil {
			return 1
		}
		return 0
	}
	if command != "serve" {
		fmt.Fprintf(os.Stderr, "nest: unknown command %q (supported: serve, version)\n", command)
		return 2
	}

	cfg, err := config.Load(os.Getenv("HUGINN_CONFIG"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: %v\n", err)
		return 1
	}

	level, err := config.ParseLogLevel(cfg.LogLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest: %v\n", err)
		return 1
	}
	logger := logging.New(level, cfg.LogFormat)

	return serve(cfg, logger)
}

func serve(cfg config.Config, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, store.Options{
		Path:        cfg.DatabasePath(),
		MaxConns:    cfg.DBMaxConns,
		BusyTimeout: cfg.DBBusyTimeout.Std(),
	})
	if err != nil {
		logger.Error("database unavailable", "error", err)
		return 1
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Warn("close database failed", "error", err)
		}
	}()

	applied, err := st.Migrate(ctx, migrations.FS, logger)
	if err != nil {
		logger.Error("migration failed", "error", err)
		return 1
	}

	nest, err := st.EnsureNest(ctx, cfg.Name, cfg.Description)
	if err != nil {
		logger.Error("nest initialization failed", "error", err)
		return 1
	}
	logger.Info("nest initialized",
		"nest_id", nest.ID,
		"migrations_applied", applied,
		"created_at", nest.CreatedAt.Format(time.RFC3339),
	)

	app := nesthttp.New(nesthttp.Options{
		Name:         cfg.Name,
		Description:  cfg.Description,
		Logger:       logger,
		ReadTimeout:  cfg.ReadTimeout.Std(),
		WriteTimeout: cfg.WriteTimeout.Std(),
		IdleTimeout:  cfg.IdleTimeout.Std(),
	})

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Address())
	if err != nil {
		logger.Error("listen failed", "addr", cfg.Address(), "error", err)
		return 1
	}

	go func() {
		<-ctx.Done()
		logger.Info("shutdown requested")
	}()

	logger.Info("nest starting",
		"addr", ln.Addr().String(),
		"env", cfg.Env,
		"api_version", version.APIVersion,
		"gateway_version", version.GatewayVersion,
		"version", version.Version,
	)

	err = app.Listener(ln, fiber.ListenConfig{
		GracefulContext:       ctx,
		ShutdownTimeout:       cfg.ShutdownTimeout.Std(),
		DisableStartupMessage: true,
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("server stopped with error", "error", err)
		return 1
	}

	logger.Info("nest stopped")
	return 0
}
