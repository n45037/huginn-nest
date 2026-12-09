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

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/admin"
	"github.com/huginn/huginn-nest/internal/attachments"
	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/config"
	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/flock"
	"github.com/huginn/huginn-nest/internal/gateway"
	nesthttp "github.com/huginn/huginn-nest/internal/http"
	"github.com/huginn/huginn-nest/internal/logging"
	"github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/media"
	"github.com/huginn/huginn-nest/internal/metrics"
	"github.com/huginn/huginn-nest/internal/nestkey"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/retention"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/internal/version"
	"github.com/huginn/huginn-nest/migrations"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	// The Lua sandbox re-executes this binary with a minimal environment. Check
	// the worker mode before config or database initialization.
	if os.Getenv(lua.WorkerEnv) == "1" {
		return lua.RunWorker(os.Stdin, os.Stdout)
	}
	if len(args) > 0 && args[0] == "lua-worker" {
		return lua.RunWorker(os.Stdin, os.Stdout)
	}

	command := "serve"
	if len(args) > 0 {
		command = args[0]
		args = args[1:]
	}

	switch command {
	case "serve":
		if len(args) > 0 {
			fmt.Fprintf(os.Stderr, "nest: unexpected arguments: %v\n", args)
			return 2
		}
		return serveCommand()
	case "version":
		if len(args) > 0 {
			fmt.Fprintf(os.Stderr, "nest version: unexpected arguments: %v\n", args)
			return 2
		}
		if _, err := fmt.Fprintln(os.Stdout, version.Version); err != nil {
			return 1
		}
		return 0
	case "invite":
		return inviteCommand(args)
	case "member":
		return memberCommand(args)
	case "lua":
		return luaCommand(args)
	case "flock":
		return flockCommand(args)
	case "backup":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "nest backup: exactly one archive path is required")
			return 2
		}
		return runBackup(args[0])
	case "restore":
		return runRestore(args)
	case "db":
		return dbCommand(args)
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "nest: unknown command %q (supported: serve, invite, member, lua, flock, backup, restore, db, version)\n", command)
		return 2
	}
}

func printUsage(out *os.File) {
	_, _ = fmt.Fprintln(out, `usage:
  nest [serve]              start the nest
  nest invite <command>     manage invites (create, list, revoke)
  nest member <command>     manage member roles (roles, role add/remove)
  nest lua <command>        manage scripts (add, list, enable, disable, logs, remove)
  nest flock <command>      manage this nest's flock listing (register, update, delete, status)
  nest backup <archive>     write a secret archive of the database, keys, and attachments
  nest restore <archive>    restore into an empty data directory (--into <dir>)
  nest db <status|integrity> inspect migrations or run SQLite integrity checks
  nest version              print the build version`)
}

func serveCommand() int {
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

	keypair, err := nestkey.LoadOrCreate(cfg.NestKeyPath())
	if err != nil {
		logger.Error("nest key unavailable", "error", err)
		return 1
	}

	flockService, err := flock.New(flock.Config{
		NestID:    nest.ID,
		PublicURL: cfg.PublicURL,
		Signer:    keypair,
		AllowHTTP: cfg.Env == "development",
	})
	if err != nil {
		logger.Error("flock client unavailable", "error", err)
		return 1
	}

	attachmentStorage, err := attachments.NewStorage(filepath.Join(cfg.DataDir, "attachments"))
	if err != nil {
		logger.Error("attachment storage unavailable", "error", err)
		return 1
	}
	attachmentService := attachments.NewService(st, attachmentStorage, nil)
	cleanupWorker := attachments.NewCleanupWorker(st, attachmentStorage, logger)

	authKey, err := nestkey.LoadOrCreate(cfg.AuthKeyPath())
	if err != nil {
		logger.Error("auth signing key unavailable", "error", err)
		return 1
	}

	authService, err := auth.New(auth.Config{
		NestID:                   nest.ID,
		RegistrationOpen:         cfg.Auth.Registration == config.RegistrationOpen,
		InviteRequired:           cfg.Auth.Registration == config.RegistrationInvite,
		AccessTokenTTL:           cfg.Auth.AccessTokenTTL.Std(),
		RefreshTokenTTL:          cfg.Auth.RefreshTokenTTL.Std(),
		ChallengeTTL:             cfg.Auth.ChallengeTTL.Std(),
		RateLimitPerMinute:       cfg.Auth.RateLimitPerMinute,
		RegistrationLimitPerHour: cfg.Auth.RegistrationLimitPerHour,
		Key:                      authKey,
		Store:                    st,
		Logger:                   logger,
	})
	if err != nil {
		logger.Error("auth initialization failed", "error", err)
		return 1
	}

	community := domain.NewCommunity(st, nil)
	if created, err := community.EnsureDefaults(ctx); err != nil {
		logger.Error("community bootstrap failed", "error", err)
		return 1
	} else if created {
		logger.Info("default community created")
	}
	members := domain.NewMembers(st, nil)
	roles := domain.NewRoles(st, nil, logger)
	permResolver := permissions.NewResolver(st)

	mediaConfig := media.DefaultConfig()
	mediaConfig.Enabled = cfg.Media.Enabled
	mediaConfig.VideoEnabled = cfg.Media.VideoEnabled
	mediaConfig.STUNURLs = cfg.Media.STUNURLs
	mediaConfig.TURNURLs = cfg.Media.TURNURLs
	mediaConfig.TURNSecret = cfg.Media.TURNSecret
	mediaConfig.TURNCredentialTTL = cfg.Media.TURNCredentialTTL.Std()
	mediaConfig.PublicIP = cfg.Media.PublicIP
	if cfg.Media.UDPPortMin > 0 {
		// Config validation bounds both values to 1024..65535 before this point.
		mediaConfig.UDPPortMin = uint16(cfg.Media.UDPPortMin) //nolint:gosec // bounded by config validation.
		mediaConfig.UDPPortMax = uint16(cfg.Media.UDPPortMax) //nolint:gosec // bounded by config validation.
	}
	mediaConfig.MaxParticipants = cfg.Media.MaxParticipants
	mediaConfig.Opus = media.OpusPolicy{
		SampleRateHz:    48000,
		Channels:        cfg.Media.OpusChannels,
		FrameDurationMS: cfg.Media.OpusFrameDurationMS,
		MaxBitrateBPS:   cfg.Media.OpusMaxBitrateBPS,
		DTX:             cfg.Media.OpusDTX,
		FEC:             cfg.Media.OpusFEC,
	}
	mediaConfig.ReconcileInterval = cfg.Media.ReconcileInterval.Std()
	mediaConfig.Channels = st
	mediaConfig.Authorizer = permResolver
	mediaConfig.Logger = logger
	mediaService, err := media.New(mediaConfig)
	if err != nil {
		logger.Error("media initialization failed", "error", err)
		return 1
	}

	var voiceBridge gateway.Voice
	if mediaService.Enabled() {
		voiceBridge = mediaService
	}

	gatewayHub, err := gateway.New(gateway.Config{
		Version:           version.GatewayVersion,
		HeartbeatInterval: cfg.Gateway.HeartbeatInterval.Std(),
		HeartbeatTimeout:  cfg.Gateway.HeartbeatTimeout.Std(),
		IdentifyTimeout:   cfg.Gateway.IdentifyTimeout.Std(),
		ResumeWindow:      cfg.Gateway.ResumeWindow.Std(),
		MaxPayloadBytes:   cfg.Gateway.MaxPayloadBytes,
		Auth:              authService,
		ChannelAuthorizer: permResolver,
		Voice:             voiceBridge,
		MemberLoader: func(ctx context.Context, userID string) (any, error) {
			member, err := members.Get(ctx, userID)
			if err != nil {
				return nil, err
			}
			return nesthttp.MemberPayload(member), nil
		},
		Logger: logger,
	})
	if err != nil {
		logger.Error("gateway initialization failed", "error", err)
		return 1
	}
	retentionWorker := retention.NewWorker(st, gatewayHub, logger)

	var luaRuntime *lua.Runtime
	if cfg.Lua.Enabled {
		executable, err := os.Executable()
		if err != nil {
			logger.Error("lua executable path unavailable", "error", err)
			return 1
		}
		luaConfig := lua.DefaultConfig()
		luaConfig.Enabled = true
		luaConfig.Timeout = time.Duration(cfg.Lua.TimeoutMS) * time.Millisecond
		luaConfig.MemoryMB = cfg.Lua.MemoryMB
		luaRunner := lua.NewRunner(executable, "lua-worker")
		luaRunner.SetLogger(logger)
		luaHost := newLuaHost(community, members, st, permResolver, gatewayHub, retentionWorker)
		luaRuntime, err = lua.New(luaConfig, st, luaRunner, luaHost, logger)
		if err != nil {
			logger.Error("lua initialization failed", "error", err)
			return 1
		}
	}
	voicePublisher := voiceEventPublisher{hub: gatewayHub, runtime: luaRuntime}
	mediaService.SetPublisher(voicePublisher)

	metricsRegistry := metrics.New(metrics.Sources{
		Store:   st,
		Gateway: gatewayHub,
		Lua:     luaRuntime,
		Media:   mediaService,
	}, version.Version, version.SpecVersion)

	app := nesthttp.New(nesthttp.Options{
		NestID:      nest.ID,
		Name:        nest.Name,
		Description: nest.Description,
		IconURL:     nest.IconURL,
		PublicURL:   cfg.PublicURL,
		PublicKey:   keypair.PublicKeyBase64(),
		Version:     version.Version,
		Logger:      logger,
		Store:       st,
		Users:       st,
		Profiles:    st,
		Metadata:    st,
		Auth:        authService,
		Community:   community,
		Members:     members,
		Roles:       roles,
		Permissions: permResolver,
		Attachments: attachmentService,
		Retention:   retentionWorker,
		Gateway:     gatewayHub,
		Media:       mediaService,
		Lua:         luaRuntime,
		Metrics:     metricsRegistry,

		ReadTimeout:  cfg.ReadTimeout.Std(),
		WriteTimeout: cfg.WriteTimeout.Std(),
		IdleTimeout:  cfg.IdleTimeout.Std(),
	})

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Address())
	if err != nil {
		logger.Error("listen failed", "addr", cfg.Address(), "error", err)
		return 1
	}

	var adminDone chan struct{}
	if cfg.Admin.Enabled {
		adminListener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.AdminAddress())
		if err != nil {
			logger.Error("admin listen failed", "addr", cfg.AdminAddress(), "error", err)
			return 1
		}
		adminApp := admin.New(admin.Options{
			Token:     cfg.Admin.Token,
			Pprof:     cfg.Admin.Pprof,
			Metrics:   metricsRegistry,
			Logger:    logger,
			Flock:     flockService,
			NestID:    nest.ID,
			PublicURL: cfg.PublicURL,
		})
		adminDone = make(chan struct{})
		go func() {
			defer close(adminDone)
			err := adminApp.Listener(adminListener, fiber.ListenConfig{
				GracefulContext:       ctx,
				ShutdownTimeout:       cfg.ShutdownTimeout.Std(),
				DisableStartupMessage: true,
			})
			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Error("admin listener stopped with error", "error", err)
			}
		}()
		logger.Info("admin listener starting", "addr", adminListener.Addr().String(), "pprof", cfg.Admin.Pprof)
	}

	go func() {
		<-ctx.Done()
		logger.Info("shutdown requested")
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.Std())
		defer cancel()
		if err := gatewayHub.Shutdown(shutdownCtx); err != nil {
			logger.Warn("gateway shutdown failed", "error", err)
		}
	}()

	logger.Info("nest starting",
		"addr", ln.Addr().String(),
		"env", cfg.Env,
		"api_version", version.APIVersion,
		"gateway_version", version.GatewayVersion,
		"version", version.Version,
	)

	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		cleanupWorker.Run(ctx)
	}()
	retentionDone := make(chan struct{})
	go func() {
		defer close(retentionDone)
		retentionWorker.Run(ctx)
	}()
	mediaDone := make(chan struct{})
	go func() {
		defer close(mediaDone)
		mediaService.Run(ctx)
	}()
	luaDone := make(chan struct{})
	if luaRuntime != nil {
		go func() {
			defer close(luaDone)
			luaRuntime.Run(ctx)
		}()
	} else {
		close(luaDone)
	}

	err = app.Listener(ln, fiber.ListenConfig{
		GracefulContext:       ctx,
		ShutdownTimeout:       cfg.ShutdownTimeout.Std(),
		DisableStartupMessage: true,
	})
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.Std())
	if shutdownErr := gatewayHub.Shutdown(shutdownCtx); shutdownErr != nil {
		logger.Warn("gateway shutdown failed", "error", shutdownErr)
	}
	mediaService.Shutdown(shutdownCtx)
	cancel()
	<-cleanupDone
	<-retentionDone
	<-mediaDone
	<-luaDone
	if adminDone != nil {
		<-adminDone
	}

	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("server stopped with error", "error", err)
		return 1
	}

	logger.Info("nest stopped")
	return 0
}
