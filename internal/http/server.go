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
	"strconv"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
	fiberrecover "github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/attachments"
	"github.com/huginn/huginn-nest/internal/auth"
	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/gateway"
	"github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/metrics"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/retention"
	"github.com/huginn/huginn-nest/internal/store"
	"github.com/huginn/huginn-nest/internal/version"
)

const (
	// APIVersion is the REST API version served under /api/.
	APIVersion = version.APIVersion
	// GatewayVersion is the WebSocket gateway version.
	GatewayVersion = version.GatewayVersion
	// maxRequestBodySize is the attachment limit plus multipart overhead.
	maxRequestBodySize = attachments.MaxBytes + (1 << 20)
	// uploadRateLimit is the process-local uploads-per-member limit.
	uploadRateLimit  = 30
	uploadRatePeriod = time.Minute
)

// Pinger reports whether the backing store is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// UserCounter reports the number of registered members.
type UserCounter interface {
	CountUsers(ctx context.Context) (int64, error)
}

// ProfileStore reads and updates per-nest user profiles.
type ProfileStore interface {
	UserByID(ctx context.Context, userID string) (store.User, error)
	UpdateUserProfile(ctx context.Context, userID string, input store.UpdateUserProfileInput) (store.User, error)
}

// NestMetadataStore reads and updates owner-edited public nest metadata.
type NestMetadataStore interface {
	Nest(ctx context.Context) (store.Nest, error)
	UpdateNestMetadata(ctx context.Context, input store.UpdateNestMetadataInput) (store.Nest, error)
}

// LuaNotifier receives committed events for the scripting runtime. It must not
// block the request path.
type LuaNotifier interface {
	Enabled() bool
	NotifyMessage(event lua.MessageEvent)
	NotifyMemberJoin(event lua.MemberEvent)
	NotifyMemberLeave(event lua.MemberEvent)
	NotifyVoice(channelID string, state any)
}

// RetentionService exposes retention settings and a non-blocking insert signal
// to the HTTP layer.
type RetentionService interface {
	Status(ctx context.Context) (retention.Status, error)
	Update(ctx context.Context, update retention.Update) (retention.Status, error)
	Notify()
}

// Options configures the HTTP server.
type Options struct {
	NestID      string
	Name        string
	Description string
	IconURL     *string
	PublicURL   string
	PublicKey   string
	Version     string
	Logger      *slog.Logger
	Store       Pinger
	Users       UserCounter
	Profiles    ProfileStore
	Metadata    NestMetadataStore
	Auth        *auth.Service
	Community   *domain.Community
	Members     *domain.Members
	Roles       *domain.Roles
	Permissions *permissions.Resolver
	Attachments *attachments.Service
	Retention   RetentionService
	Gateway     *gateway.Hub
	// Media is the voice subsystem. Nil keeps the voice routes and flags off.
	Media VoiceService
	// Lua is the sandboxed scripting runtime. Nil keeps the feature flag off.
	Lua LuaNotifier
	// Metrics observes public requests when the admin listener is enabled.
	Metrics *metrics.Metrics

	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
	ReadyTimeout time.Duration
}

type server struct {
	nestID       string
	name         string
	description  string
	iconURL      *string
	publicURL    string
	publicKey    string
	version      string
	logger       *slog.Logger
	store        Pinger
	users        UserCounter
	profiles     ProfileStore
	metadata     NestMetadataStore
	auth         *auth.Service
	community    *domain.Community
	members      *domain.Members
	roles        *domain.Roles
	permissions  *permissions.Resolver
	attachments  *attachments.Service
	retention    RetentionService
	gateway      *gateway.Hub
	voice        VoiceService
	lua          LuaNotifier
	metrics      *metrics.Metrics
	messageLimit *fixedWindowLimiter
	uploadLimit  *fixedWindowLimiter
	typingLimit  *fixedWindowLimiter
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
	publicURL := opts.PublicURL
	if publicURL == "" {
		publicURL = "http://localhost:8080"
	}

	s := &server{
		nestID:       opts.NestID,
		name:         opts.Name,
		description:  opts.Description,
		iconURL:      opts.IconURL,
		publicURL:    publicURL,
		publicKey:    opts.PublicKey,
		version:      nestVersion,
		logger:       logger,
		store:        opts.Store,
		users:        opts.Users,
		profiles:     opts.Profiles,
		metadata:     opts.Metadata,
		auth:         opts.Auth,
		community:    opts.Community,
		members:      opts.Members,
		roles:        opts.Roles,
		permissions:  opts.Permissions,
		attachments:  opts.Attachments,
		retention:    opts.Retention,
		gateway:      opts.Gateway,
		voice:        opts.Media,
		lua:          opts.Lua,
		metrics:      opts.Metrics,
		messageLimit: newFixedWindowLimiter(messageRateLimit, messageRatePeriod),
		typingLimit:  newFixedWindowLimiter(1, 3*time.Second),
		uploadLimit:  newFixedWindowLimiter(uploadRateLimit, uploadRatePeriod),
		readyTimeout: readyTimeout,
	}

	app := fiber.New(fiber.Config{
		AppName:      opts.Name,
		ReadTimeout:  opts.ReadTimeout,
		WriteTimeout: opts.WriteTimeout,
		IdleTimeout:  opts.IdleTimeout,
		BodyLimit:    maxRequestBodySize,
		ErrorHandler: errorHandler(logger),
	})

	app.Use(sanitizeRequestID())
	app.Use(securityHeaders(publicURL))
	app.Use(limitJSONBody(maxJSONBodyBytes))
	app.Use(requestid.New())
	app.Use(specVersionHeader())
	app.Use(requestLogger(logger))
	app.Use(fiberrecover.New(fiberrecover.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(c fiber.Ctx, recovered any) {
			logger.Error("panic recovered",
				"request_id", requestid.FromContext(c),
				"panic", recovered,
				"stack", string(debug.Stack()),
			)
		},
	}))

	if s.metrics != nil {
		app.Use(s.observeMetrics())
	}

	app.Get("/healthz", s.healthz)
	app.Get("/readyz", s.readyz)
	app.Get("/.well-known/huginn", s.wellKnown)
	app.Get("/.well-known/huginn-nest.json", s.deprecatedWellKnown)
	app.Get("/api/v1/nest", s.nestInfo)
	if s.auth != nil && s.metadata != nil {
		app.Patch("/api/v1/nest", s.requireAuth, requireJSON, s.updateNest)
	}

	if s.auth != nil {
		app.Post("/api/v1/auth/challenge", noStore, requireJSON, s.authChallenge)
		app.Post("/api/v1/auth/register", noStore, requireJSON, s.authRegister)
		app.Post("/api/v1/auth/verify", noStore, requireJSON, s.authVerify)
		app.Post("/api/v1/auth/refresh", noStore, requireJSON, s.authRefresh)
		app.Post("/api/v1/auth/logout", noStore, requireJSON, s.authLogout)
		app.Get("/api/v1/users/@me", noStore, s.requireAuth, s.currentUser)
		if s.profiles != nil {
			app.Patch("/api/v1/users/@me", noStore, s.requireAuth, requireJSON, s.updateCurrentUser)
			app.Get("/api/v1/users/:user_id", noStore, s.requireAuth, s.getUserProfile)
		}
	}

	if s.auth != nil && s.community != nil {
		app.Get("/api/v1/nest/rooms", s.requireAuth, s.listRooms)
		app.Post("/api/v1/nest/rooms", s.requireAuth, requireJSON, s.createRoom)
		app.Get("/api/v1/nest/rooms/:room_id", s.requireAuth, s.getRoom)
		app.Patch("/api/v1/nest/rooms/:room_id", s.requireAuth, requireJSON, s.updateRoom)
		app.Delete("/api/v1/nest/rooms/:room_id", s.requireAuth, s.deleteRoom)

		app.Get("/api/v1/nest/channels", s.requireAuth, s.listChannels)
		app.Post("/api/v1/nest/channels", s.requireAuth, requireJSON, s.createChannel)
		app.Get("/api/v1/nest/channels/:channel_id", s.requireAuth, s.getChannel)
		app.Patch("/api/v1/nest/channels/:channel_id", s.requireAuth, requireJSON, s.updateChannel)
		app.Delete("/api/v1/nest/channels/:channel_id", s.requireAuth, s.deleteChannel)

		app.Get("/api/v1/channels/:channel_id/messages", s.requireAuth, s.listMessages)
		app.Post("/api/v1/channels/:channel_id/messages", s.requireAuth, requireJSON, s.createMessage)
		app.Get("/api/v1/channels/:channel_id/messages/:message_id", s.requireAuth, s.getMessage)
		app.Patch("/api/v1/channels/:channel_id/messages/:message_id", s.requireAuth, requireJSON, s.updateMessage)
		app.Delete("/api/v1/channels/:channel_id/messages/:message_id", s.requireAuth, s.deleteMessage)
		app.Post("/api/v1/channels/:channel_id/typing", s.requireAuth, s.sendTyping)
		app.Put("/api/v1/channels/:channel_id/messages/:message_id/reactions/:emoji/@me", s.requireAuth, s.addReaction)
		app.Delete("/api/v1/channels/:channel_id/messages/:message_id/reactions/:emoji/@me", s.requireAuth, s.removeReaction)
	}

	if s.auth != nil && s.members != nil {
		app.Get("/api/v1/nest/members", s.requireAuth, s.listMembers)
		app.Get("/api/v1/nest/members/:user_id", s.requireAuth, s.getMember)
		app.Patch("/api/v1/nest/members/:user_id", s.requireAuth, requireJSON, s.updateMember)
	}

	if s.auth != nil && s.roles != nil {
		app.Get("/api/v1/nest/roles", s.requireAuth, s.listRoles)
		app.Post("/api/v1/nest/roles", s.requireAuth, requireJSON, s.createRole)
		app.Get("/api/v1/nest/roles/:role_id", s.requireAuth, s.getRole)
		app.Patch("/api/v1/nest/roles/:role_id", s.requireAuth, requireJSON, s.updateRole)
		app.Delete("/api/v1/nest/roles/:role_id", s.requireAuth, s.deleteRole)
	}

	if s.auth != nil && s.retention != nil {
		app.Get("/api/v1/nest/retention", s.requireAuth, noStore, s.getRetention)
		app.Patch("/api/v1/nest/retention", s.requireAuth, noStore, requireJSON, s.updateRetention)
	}

	if s.auth != nil && s.attachments != nil {
		app.Post("/api/v1/channels/:channel_id/attachments", s.requireAuth, s.uploadAttachment)
		app.Get("/api/v1/attachments/:attachment_id", s.requireAuth, s.downloadAttachment)
	}

	if s.auth != nil && s.voice != nil {
		app.Get("/api/v1/channels/:channel_id/voice", s.requireAuth, s.voiceRoster)
		app.Post("/api/v1/channels/:channel_id/voice", s.requireAuth, s.voiceJoin)
		app.Patch("/api/v1/channels/:channel_id/voice", s.requireAuth, requireJSON, s.voiceUpdate)
		app.Delete("/api/v1/channels/:channel_id/voice", s.requireAuth, s.voiceLeave)
		app.Patch("/api/v1/channels/:channel_id/voice/:user_id", s.requireAuth, requireJSON, s.voiceModerate)
	}

	if s.gateway != nil {
		app.Get("/gateway/v1",
			func(c fiber.Ctx) error {
				if !websocket.IsWebSocketUpgrade(c) {
					return writeAPIError(c,
						fiber.StatusBadRequest,
						"invalid_request",
						"This endpoint requires a WebSocket upgrade.",
						nil,
					)
				}
				if allowed, retryAfter := s.gateway.AllowConnection(c.IP()); !allowed {
					c.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfter))
					return writeAPIError(c,
						fiber.StatusTooManyRequests,
						"rate_limited",
						"Too many gateway connections.",
						map[string]any{"retry_after": retryAfter},
					)
				}
				return c.Next()
			},
			websocket.New(func(conn *websocket.Conn) {
				s.gateway.Serve(conn.Conn)
			}, websocket.Config{
				RecoverHandler: func(conn *websocket.Conn) {
					if recovered := recover(); recovered != nil {
						s.logger.Error("gateway panic recovered",
							"panic", recovered,
							"stack", string(debug.Stack()),
						)
						_ = conn.Close()
					}
				},
			}),
		)
	}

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
