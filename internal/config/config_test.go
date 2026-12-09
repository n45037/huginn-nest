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

package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nest.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Port != 8080 {
		t.Errorf("port = %d, want 8080", cfg.Port)
	}
	if cfg.Address() != "0.0.0.0:8080" {
		t.Errorf("address = %q", cfg.Address())
	}
	if cfg.DataDir != "./data" {
		t.Errorf("data dir = %q, want ./data", cfg.DataDir)
	}
	if cfg.DatabasePath() != filepath.Join("./data", "nest.db") {
		t.Errorf("database path = %q", cfg.DatabasePath())
	}
	if cfg.ShutdownTimeout.Std() != 10*time.Second {
		t.Errorf("shutdown timeout = %s", cfg.ShutdownTimeout.Std())
	}
	if cfg.LogFormat != "text" {
		t.Errorf("log format = %q", cfg.LogFormat)
	}
	if cfg.PublicURL != "http://localhost:8080" {
		t.Errorf("public_url = %q", cfg.PublicURL)
	}
	if cfg.Auth.Registration != RegistrationOpen {
		t.Errorf("auth.registration = %q", cfg.Auth.Registration)
	}
	if cfg.Auth.AccessTokenTTL.Std() != 15*time.Minute {
		t.Errorf("auth.access_token_ttl = %s", cfg.Auth.AccessTokenTTL.Std())
	}
	if cfg.Auth.RefreshTokenTTL.Std() != 30*24*time.Hour {
		t.Errorf("auth.refresh_token_ttl = %s", cfg.Auth.RefreshTokenTTL.Std())
	}
	if cfg.Auth.ChallengeTTL.Std() != time.Minute {
		t.Errorf("auth.challenge_ttl = %s", cfg.Auth.ChallengeTTL.Std())
	}
	if cfg.Gateway.HeartbeatInterval.Std() != 30*time.Second {
		t.Errorf("gateway.heartbeat_interval = %s", cfg.Gateway.HeartbeatInterval.Std())
	}
	if cfg.Lua.Enabled {
		t.Error("lua.enabled = true, want false by default")
	}
	if cfg.Lua.TimeoutMS != 500 || cfg.Lua.MemoryMB != 32 {
		t.Errorf("lua defaults = timeout %d memory %d", cfg.Lua.TimeoutMS, cfg.Lua.MemoryMB)
	}
	if cfg.Admin.Enabled {
		t.Error("admin.enabled = true, want false by default")
	}
	if cfg.Admin.Host != "127.0.0.1" || cfg.Admin.Port != 9090 || cfg.Admin.Pprof {
		t.Errorf("admin defaults = %+v", cfg.Admin)
	}
	if !cfg.Media.Enabled || !cfg.Media.VideoEnabled {
		t.Errorf("media defaults = enabled %v video %v, want both true", cfg.Media.Enabled, cfg.Media.VideoEnabled)
	}
	if cfg.Gateway.HeartbeatTimeout.Std() != 10*time.Second {
		t.Errorf("gateway.heartbeat_timeout = %s", cfg.Gateway.HeartbeatTimeout.Std())
	}
	if cfg.Gateway.IdentifyTimeout.Std() != 10*time.Second {
		t.Errorf("gateway.identify_timeout = %s", cfg.Gateway.IdentifyTimeout.Std())
	}
	if cfg.Gateway.ResumeWindow.Std() != 5*time.Minute {
		t.Errorf("gateway.resume_window = %s", cfg.Gateway.ResumeWindow.Std())
	}
	if cfg.Gateway.MaxPayloadBytes != 1<<20 {
		t.Errorf("gateway.max_payload_bytes = %d", cfg.Gateway.MaxPayloadBytes)
	}
	if cfg.Gateway.ConnectionRatePerMinute != 60 {
		t.Errorf("gateway.connection_rate_per_minute = %d", cfg.Gateway.ConnectionRatePerMinute)
	}
}

func TestLoadFileAndEnvOverride(t *testing.T) {
	path := writeConfig(t, `
env = "test"
host = "127.0.0.1"
port = 9000
name = "File Nest"
description = "From the file."
data_dir = "/var/lib/file-nest"
db_max_conns = 2
db_busy_timeout = "2s"
shutdown_timeout = "3s"
log_level = "debug"
log_format = "json"

[auth]
registration = "closed"
access_token_ttl = "5m"
refresh_token_ttl = "48h"
challenge_ttl = "30s"
rate_limit_per_minute = 10
registration_limit_per_hour = 5

[gateway]
heartbeat_interval = "20s"
heartbeat_timeout = "8s"
identify_timeout = "5s"
resume_window = "6m"
max_payload_bytes = 2097152
connection_rate_per_minute = 12

[media]
video_enabled = false
`)
	t.Setenv("HUGINN_PORT", "9100")
	t.Setenv("HUGINN_NAME", "Env Nest")
	t.Setenv("HUGINN_LOG_LEVEL", "warn")
	t.Setenv("HUGINN_PUBLIC_URL", "https://nest.example.test/")
	t.Setenv("HUGINN_AUTH_REGISTRATION", "open")
	t.Setenv("HUGINN_AUTH_ACCESS_TOKEN_TTL", "10m")
	t.Setenv("HUGINN_GATEWAY_HEARTBEAT_INTERVAL", "25s")
	t.Setenv("HUGINN_GATEWAY_CONNECTION_RATE_PER_MINUTE", "15")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Port != 9100 {
		t.Errorf("port = %d, want env override 9100", cfg.Port)
	}
	if cfg.Name != "Env Nest" {
		t.Errorf("name = %q, want env override", cfg.Name)
	}
	if cfg.Env != "test" {
		t.Errorf("env = %q, want file value", cfg.Env)
	}
	if cfg.PublicURL != "https://nest.example.test" {
		t.Errorf("public_url = %q, want normalized value", cfg.PublicURL)
	}
	if cfg.Description != "From the file." {
		t.Errorf("description = %q, want file value", cfg.Description)
	}
	if cfg.DataDir != "/var/lib/file-nest" {
		t.Errorf("data dir = %q, want file value", cfg.DataDir)
	}
	if cfg.DBBusyTimeout.Std() != 2*time.Second {
		t.Errorf("db busy timeout = %s", cfg.DBBusyTimeout.Std())
	}
	if cfg.ShutdownTimeout.Std() != 3*time.Second {
		t.Errorf("shutdown timeout = %s", cfg.ShutdownTimeout.Std())
	}
	level, err := ParseLogLevel(cfg.LogLevel)
	if err != nil || level != slog.LevelWarn {
		t.Errorf("log level = %v, %v", level, err)
	}
	if cfg.Auth.Registration != RegistrationOpen {
		t.Errorf("auth.registration = %q, want env override", cfg.Auth.Registration)
	}
	if cfg.Auth.AccessTokenTTL.Std() != 10*time.Minute {
		t.Errorf("auth.access_token_ttl = %s, want env override", cfg.Auth.AccessTokenTTL.Std())
	}
	if cfg.Auth.RefreshTokenTTL.Std() != 48*time.Hour {
		t.Errorf("auth.refresh_token_ttl = %s, want file value", cfg.Auth.RefreshTokenTTL.Std())
	}
	if cfg.Auth.RateLimitPerMinute != 10 || cfg.Auth.RegistrationLimitPerHour != 5 {
		t.Errorf("auth rate limits = %d/%d, want file values", cfg.Auth.RateLimitPerMinute, cfg.Auth.RegistrationLimitPerHour)
	}
	if cfg.Gateway.HeartbeatInterval.Std() != 25*time.Second {
		t.Errorf("gateway.heartbeat_interval = %s, want env override", cfg.Gateway.HeartbeatInterval.Std())
	}
	if cfg.Gateway.HeartbeatTimeout.Std() != 8*time.Second {
		t.Errorf("gateway.heartbeat_timeout = %s, want file value", cfg.Gateway.HeartbeatTimeout.Std())
	}
	if cfg.Gateway.ResumeWindow.Std() != 6*time.Minute {
		t.Errorf("gateway.resume_window = %s, want file value", cfg.Gateway.ResumeWindow.Std())
	}
	if cfg.Gateway.MaxPayloadBytes != 2097152 {
		t.Errorf("gateway.max_payload_bytes = %d, want file value", cfg.Gateway.MaxPayloadBytes)
	}
	if cfg.Gateway.ConnectionRatePerMinute != 15 {
		t.Errorf("gateway.connection_rate_per_minute = %d, want env override", cfg.Gateway.ConnectionRatePerMinute)
	}
	if cfg.Media.VideoEnabled {
		t.Error("media.video_enabled = true, want file value false")
	}
}

func TestLoadMediaEnvOverrides(t *testing.T) {
	t.Setenv("HUGINN_MEDIA_ENABLED", "true")
	t.Setenv("HUGINN_MEDIA_VIDEO_ENABLED", "false")
	t.Setenv("HUGINN_MEDIA_STUN_URLS", "stun:stun.example.test:3478, stuns:stun.example.test:5349")
	t.Setenv("HUGINN_MEDIA_TURN_URLS", "turns:turn.example.test:5349")
	t.Setenv("HUGINN_MEDIA_TURN_SECRET", "a-very-long-turn-secret")
	t.Setenv("HUGINN_MEDIA_TURN_CREDENTIAL_TTL", "2h")
	t.Setenv("HUGINN_MEDIA_PUBLIC_IP", "203.0.113.7")
	t.Setenv("HUGINN_MEDIA_UDP_PORT_MIN", "50000")
	t.Setenv("HUGINN_MEDIA_UDP_PORT_MAX", "50100")
	t.Setenv("HUGINN_MEDIA_MAX_PARTICIPANTS", "25")
	t.Setenv("HUGINN_MEDIA_OPUS_CHANNELS", "1")
	t.Setenv("HUGINN_MEDIA_OPUS_FRAME_DURATION_MS", "40")
	t.Setenv("HUGINN_MEDIA_OPUS_MAX_BITRATE_BPS", "32000")
	t.Setenv("HUGINN_MEDIA_OPUS_DTX", "false")
	t.Setenv("HUGINN_MEDIA_OPUS_FEC", "false")
	t.Setenv("HUGINN_MEDIA_RECONCILE_INTERVAL", "45s")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Media.Enabled {
		t.Error("media.enabled = false")
	}
	if cfg.Media.VideoEnabled {
		t.Error("media.video_enabled = true, want the environment override false")
	}
	if len(cfg.Media.STUNURLs) != 2 || cfg.Media.STUNURLs[1] != "stuns:stun.example.test:5349" {
		t.Errorf("media.stun_urls = %v", cfg.Media.STUNURLs)
	}
	if len(cfg.Media.TURNURLs) != 1 || cfg.Media.TURNSecret != "a-very-long-turn-secret" {
		t.Errorf("media TURN = %v %q", cfg.Media.TURNURLs, cfg.Media.TURNSecret)
	}
	if cfg.Media.TURNCredentialTTL.Std() != 2*time.Hour {
		t.Errorf("media.turn_credential_ttl = %s", cfg.Media.TURNCredentialTTL.Std())
	}
	if cfg.Media.PublicIP != "203.0.113.7" || cfg.Media.UDPPortMin != 50000 || cfg.Media.UDPPortMax != 50100 {
		t.Errorf("media address = %q %d-%d", cfg.Media.PublicIP, cfg.Media.UDPPortMin, cfg.Media.UDPPortMax)
	}
	if cfg.Media.MaxParticipants != 25 || cfg.Media.OpusChannels != 1 || cfg.Media.OpusFrameDurationMS != 40 ||
		cfg.Media.OpusMaxBitrateBPS != 32000 || cfg.Media.OpusDTX || cfg.Media.OpusFEC {
		t.Errorf("media policy = %+v", cfg.Media)
	}
	if cfg.Media.ReconcileInterval.Std() != 45*time.Second {
		t.Errorf("media.reconcile_interval = %s", cfg.Media.ReconcileInterval.Std())
	}
}

func TestLoadLuaEnvOverrides(t *testing.T) {
	t.Setenv("HUGINN_LUA_ENABLED", "true")
	t.Setenv("HUGINN_LUA_TIMEOUT_MS", "750")
	t.Setenv("HUGINN_LUA_MEMORY_MB", "48")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Lua.Enabled || cfg.Lua.TimeoutMS != 750 || cfg.Lua.MemoryMB != 48 {
		t.Fatalf("lua config = %+v", cfg.Lua)
	}

	t.Setenv("HUGINN_LUA_TIMEOUT_MS", "10")
	if _, err := Load(""); err == nil {
		t.Fatal("invalid lua timeout accepted")
	}
}

func TestAdminConfigValidation(t *testing.T) {
	t.Setenv("HUGINN_ADMIN_ENABLED", "true")
	t.Setenv("HUGINN_ADMIN_HOST", "127.0.0.1")
	t.Setenv("HUGINN_ADMIN_PORT", "9091")
	t.Setenv("HUGINN_ADMIN_PPROF", "true")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Admin.Enabled || cfg.AdminAddress() != "127.0.0.1:9091" || !cfg.Admin.Pprof {
		t.Fatalf("admin config = %+v", cfg.Admin)
	}

	t.Setenv("HUGINN_ADMIN_HOST", "0.0.0.0")
	if _, err := Load(""); err == nil {
		t.Fatal("public admin bind without a token was accepted")
	}
	t.Setenv("HUGINN_ADMIN_TOKEN", "short")
	if _, err := Load(""); err == nil {
		t.Fatal("short admin token was accepted")
	}
	t.Setenv("HUGINN_ADMIN_TOKEN", "a-long-enough-admin-token")
	if _, err := Load(""); err != nil {
		t.Fatalf("Load with token: %v", err)
	}
}

func TestLoadRejectsMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Fatal("expected error for missing config file")
	}
}

func TestLoadRejectsInvalidEnv(t *testing.T) {
	t.Setenv("HUGINN_PORT", "not-a-number")

	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "HUGINN_PORT") {
		t.Fatalf("error = %v, want HUGINN_PORT error", err)
	}
}

func TestLoadRejectsInvalidDuration(t *testing.T) {
	t.Setenv("HUGINN_SHUTDOWN_TIMEOUT", "soon")

	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "HUGINN_SHUTDOWN_TIMEOUT") {
		t.Fatalf("error = %v, want HUGINN_SHUTDOWN_TIMEOUT error", err)
	}
}

func TestInviteRegistrationModeValid(t *testing.T) {
	cfg := Defaults()
	cfg.Auth.Registration = RegistrationInvite
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidate(t *testing.T) {
	valid := Defaults()

	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{
			name:   "invalid port",
			mutate: func(c *Config) { c.Port = 70000 },
			want:   "port",
		},
		{
			name:   "empty name",
			mutate: func(c *Config) { c.Name = "  " },
			want:   "name",
		},
		{
			name:   "long description",
			mutate: func(c *Config) { c.Description = strings.Repeat("x", 2001) },
			want:   "description",
		},
		{
			name:   "bad public url scheme",
			mutate: func(c *Config) { c.PublicURL = "ftp://nest.example.test" },
			want:   "public_url",
		},
		{
			name:   "public url without host",
			mutate: func(c *Config) { c.PublicURL = "https://" },
			want:   "public_url",
		},
		{
			name:   "public url with credentials",
			mutate: func(c *Config) { c.PublicURL = "https://user:pass@nest.example.test" },
			want:   "public_url",
		},
		{
			name:   "public url with query",
			mutate: func(c *Config) { c.PublicURL = "https://nest.example.test?x=1" },
			want:   "public_url",
		},
		{
			name:   "empty data dir",
			mutate: func(c *Config) { c.DataDir = " " },
			want:   "data_dir",
		},
		{
			name:   "invalid db max conns",
			mutate: func(c *Config) { c.DBMaxConns = 0 },
			want:   "db_max_conns",
		},
		{
			name:   "invalid log level",
			mutate: func(c *Config) { c.LogLevel = "verbose" },
			want:   "log_level",
		},
		{
			name:   "invalid log format",
			mutate: func(c *Config) { c.LogFormat = "xml" },
			want:   "log_format",
		},
		{
			name:   "invalid registration mode",
			mutate: func(c *Config) { c.Auth.Registration = "sometimes" },
			want:   "auth.registration",
		},
		{
			name:   "access token not shorter than refresh",
			mutate: func(c *Config) { c.Auth.AccessTokenTTL = c.Auth.RefreshTokenTTL },
			want:   "access_token_ttl",
		},
		{
			name:   "challenge too long",
			mutate: func(c *Config) { c.Auth.ChallengeTTL = Duration(time.Hour) },
			want:   "challenge_ttl",
		},
		{
			name:   "negative rate limit",
			mutate: func(c *Config) { c.Auth.RateLimitPerMinute = -1 },
			want:   "rate_limit_per_minute",
		},
		{
			name:   "gateway heartbeat too fast",
			mutate: func(c *Config) { c.Gateway.HeartbeatInterval = Duration(500 * time.Millisecond) },
			want:   "gateway.heartbeat_interval",
		},
		{
			name:   "gateway timeout above interval",
			mutate: func(c *Config) { c.Gateway.HeartbeatTimeout = Duration(time.Minute) },
			want:   "gateway.heartbeat_timeout",
		},
		{
			name:   "gateway resume window too short",
			mutate: func(c *Config) { c.Gateway.ResumeWindow = Duration(time.Minute) },
			want:   "gateway.resume_window",
		},
		{
			name:   "gateway identify timeout too long",
			mutate: func(c *Config) { c.Gateway.IdentifyTimeout = Duration(11 * time.Second) },
			want:   "gateway.identify_timeout",
		},
		{
			name:   "gateway payload too small",
			mutate: func(c *Config) { c.Gateway.MaxPayloadBytes = 1 },
			want:   "gateway.max_payload_bytes",
		},
		{
			name:   "gateway negative connection rate",
			mutate: func(c *Config) { c.Gateway.ConnectionRatePerMinute = -1 },
			want:   "gateway.connection_rate_per_minute",
		},
		{
			name:   "non-positive shutdown timeout",
			mutate: func(c *Config) { c.ShutdownTimeout = 0 },
			want:   "shutdown_timeout",
		},
		{
			name:   "media turn urls without secret",
			mutate: func(c *Config) { c.Media.TURNURLs = []string{"turn:turn.example.test:3478"} },
			want:   "media.turn_secret",
		},
		{
			name:   "media stun scheme",
			mutate: func(c *Config) { c.Media.STUNURLs = []string{"turn:stun.example.test:3478"} },
			want:   "media.stun_urls",
		},
		{
			name: "media turn scheme",
			mutate: func(c *Config) {
				c.Media.TURNURLs = []string{"stun:turn.example.test:3478"}
				c.Media.TURNSecret = "a-very-long-turn-secret"
			},
			want: "media.turn_urls",
		},
		{
			name:   "media public ip",
			mutate: func(c *Config) { c.Media.PublicIP = "not-an-ip" },
			want:   "media.public_ip",
		},
		{
			name:   "media half port range",
			mutate: func(c *Config) { c.Media.UDPPortMin = 5000 },
			want:   "media.udp_port_min",
		},
		{
			name:   "media port range order",
			mutate: func(c *Config) { c.Media.UDPPortMin = 6000; c.Media.UDPPortMax = 5000 },
			want:   "media.udp_port_max",
		},
		{
			name:   "media participants",
			mutate: func(c *Config) { c.Media.MaxParticipants = 1 },
			want:   "media.max_participants",
		},
		{
			name:   "media opus channels",
			mutate: func(c *Config) { c.Media.OpusChannels = 3 },
			want:   "media.opus_channels",
		},
		{
			name:   "media opus frame",
			mutate: func(c *Config) { c.Media.OpusFrameDurationMS = 25 },
			want:   "media.opus_frame_duration_ms",
		},
		{
			name:   "media opus bitrate",
			mutate: func(c *Config) { c.Media.OpusMaxBitrateBPS = 1000 },
			want:   "media.opus_max_bitrate_bps",
		},
		{
			name:   "media reconcile interval",
			mutate: func(c *Config) { c.Media.ReconcileInterval = 0 },
			want:   "media.reconcile_interval",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want mention of %q", err, tt.want)
			}
		})
	}
}
