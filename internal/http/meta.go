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
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/version"
)

// Protocol limits advertised by this build. They are enforced as the
// corresponding features land.
const (
	maxMessageLength   = 4000
	maxAttachmentBytes = 25 * 1024 * 1024
)

// wellKnownDocument is the normative WellKnownDocument served at
// /.well-known/huginn.
type wellKnownDocument struct {
	SpecVersion string          `json:"spec_version"`
	Nest        nestSummary     `json:"nest"`
	PublicKey   string          `json:"public_key,omitempty"`
	Software    softwareInfo    `json:"software"`
	API         apiInfo         `json:"api"`
	Gateway     gatewayInfo     `json:"gateway"`
	Features    map[string]bool `json:"features"`
	Limits      nestLimits      `json:"limits"`
}

type nestSummary struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	IconURL     *string `json:"icon_url"`
	PublicURL   string  `json:"public_url"`
}

type softwareInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type apiInfo struct {
	Versions []string `json:"versions"`
	BaseURL  string   `json:"base_url"`
}

type gatewayInfo struct {
	Versions []string `json:"versions"`
	URL      string   `json:"url"`
}

type nestLimits struct {
	MessageLength int `json:"message_length"`
	AttachmentMB  int `json:"attachment_mb"`
}

// nestInfoResponse is the normative NestInfo served at GET /api/v1/nest.
type nestInfoResponse struct {
	Nest            nestSummary     `json:"nest"`
	Stats           nestStats       `json:"stats"`
	Features        map[string]bool `json:"features"`
	Limits          nestLimits      `json:"limits"`
	APIVersions     []string        `json:"api_versions"`
	GatewayVersions []string        `json:"gateway_versions"`
}

type nestStats struct {
	Members int64 `json:"members"`
	Online  int64 `json:"online"`
}

// featuresForBuild reports capabilities implemented by this build. Update the
// flags as chunks land.
func featuresForBuild(mediaEnabled, videoEnabled, luaEnabled bool) map[string]bool {
	return map[string]bool{
		"flock_registration": true,
		"lua":                luaEnabled,
		"media":              mediaEnabled,
		"search":             false,
		"video":              mediaEnabled && videoEnabled,
		"voice":              mediaEnabled,
	}
}

func (s *server) features() map[string]bool {
	mediaEnabled := s.voice != nil && s.voice.Enabled()
	videoEnabled := mediaEnabled && s.voice.VideoEnabled()
	luaEnabled := s.lua != nil && s.lua.Enabled()
	return featuresForBuild(mediaEnabled, videoEnabled, luaEnabled)
}

func (s *server) summary() nestSummary {
	var description *string
	if s.description != "" {
		value := s.description
		description = &value
	}
	return nestSummary{
		ID:          s.nestID,
		Name:        s.name,
		Description: description,
		IconURL:     s.iconURL,
		PublicURL:   s.publicURL,
	}
}

func (s *server) limits() nestLimits {
	return nestLimits{
		MessageLength: maxMessageLength,
		AttachmentMB:  maxAttachmentBytes / (1024 * 1024),
	}
}

func (s *server) wellKnownDocument() wellKnownDocument {
	return wellKnownDocument{
		SpecVersion: version.SpecVersion,
		Nest:        s.summary(),
		PublicKey:   s.publicKey,
		Software: softwareInfo{
			Name:    "huginn-nest",
			Version: s.version,
		},
		API: apiInfo{
			Versions: []string{APIVersion},
			BaseURL:  strings.TrimRight(s.publicURL, "/") + "/api/v1",
		},
		Gateway: gatewayInfo{
			Versions: []string{GatewayVersion},
			URL:      gatewayURL(s.publicURL),
		},
		Features: s.features(),
		Limits:   s.limits(),
	}
}

func gatewayURL(publicURL string) string {
	u, err := url.Parse(publicURL)
	if err != nil {
		return publicURL + "/gateway/v1"
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/gateway/v1"
	u.RawPath = ""
	return u.String()
}

func (s *server) nestInfoResponse() nestInfoResponse {
	return nestInfoResponse{
		Nest:            s.summary(),
		Features:        s.features(),
		Limits:          s.limits(),
		APIVersions:     []string{APIVersion},
		GatewayVersions: []string{GatewayVersion},
	}
}

func (s *server) wellKnown(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	return c.JSON(s.wellKnownDocument())
}

func (s *server) nestInfo(c fiber.Ctx) error {
	response := s.nestInfoResponse()
	if s.users != nil {
		members, err := s.users.CountUsers(c.Context())
		if err != nil {
			return err
		}
		response.Stats.Members = members
	}
	return c.JSON(response)
}

// deprecatedWellKnown serves the pre-1.0.0-rc.1 placeholder path. It is an
// alias of the normative document and may be removed in a future major API.
func (s *server) deprecatedWellKnown(c fiber.Ctx) error {
	return s.wellKnown(c)
}

// specVersionHeader identifies the pinned protocol version on every response.
func specVersionHeader() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set("Huginn-Spec-Version", version.SpecVersion)
		return c.Next()
	}
}

// sanitizeRequestID drops a client-supplied request ID that violates the
// protocol's 1-128 URL-safe-character rule, so requestid generates a new one.
func sanitizeRequestID() fiber.Handler {
	return func(c fiber.Ctx) error {
		if rid := c.Get("X-Request-Id"); rid != "" && !validRequestID(rid) {
			c.Request().Header.Del("X-Request-Id")
			c.Request().Header.Del("X-Request-ID")
		}
		return c.Next()
	}
}

func validRequestID(rid string) bool {
	if len(rid) < 1 || len(rid) > 128 {
		return false
	}
	for i := 0; i < len(rid); i++ {
		switch c := rid[i]; {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '.', c == '_', c == '~', c == '-':
		default:
			return false
		}
	}
	return true
}
