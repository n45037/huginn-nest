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

// Package config loads nest configuration from an optional TOML file and
// HUGINN_* environment overrides.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Duration is a time.Duration that decodes from TOML strings such as "30s".
type Duration time.Duration

// UnmarshalText implements encoding.TextUnmarshaler for TOML decoding.
func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", text, err)
	}
	*d = Duration(v)
	return nil
}

// Std returns the value as a time.Duration.
func (d Duration) Std() time.Duration {
	return time.Duration(d)
}

// AuthConfig controls identity and token behavior.
type AuthConfig struct {
	Registration             string   `toml:"registration"`
	AccessTokenTTL           Duration `toml:"access_token_ttl"`
	RefreshTokenTTL          Duration `toml:"refresh_token_ttl"`
	ChallengeTTL             Duration `toml:"challenge_ttl"`
	RateLimitPerMinute       int      `toml:"rate_limit_per_minute"`
	RegistrationLimitPerHour int      `toml:"registration_limit_per_hour"`
}

const (
	// RegistrationOpen allows anyone with a key to create an account.
	RegistrationOpen = "open"
	// RegistrationInvite requires a valid, unexpired invite code.
	RegistrationInvite = "invite"
	// RegistrationClosed rejects every new account, even with an invite.
	RegistrationClosed = "closed"
)

// GatewayConfig controls the WebSocket gateway lifecycle.
type GatewayConfig struct {
	HeartbeatInterval       Duration `toml:"heartbeat_interval"`
	HeartbeatTimeout        Duration `toml:"heartbeat_timeout"`
	IdentifyTimeout         Duration `toml:"identify_timeout"`
	ResumeWindow            Duration `toml:"resume_window"`
	MaxPayloadBytes         int64    `toml:"max_payload_bytes"`
	ConnectionRatePerMinute int      `toml:"connection_rate_per_minute"`
}

// MediaConfig controls the embedded voice and video subsystem.
type MediaConfig struct {
	Enabled             bool     `toml:"enabled"`
	VideoEnabled        bool     `toml:"video_enabled"`
	STUNURLs            []string `toml:"stun_urls"`
	TURNURLs            []string `toml:"turn_urls"`
	TURNSecret          string   `toml:"turn_secret"`
	TURNCredentialTTL   Duration `toml:"turn_credential_ttl"`
	PublicIP            string   `toml:"public_ip"`
	UDPPortMin          int      `toml:"udp_port_min"`
	UDPPortMax          int      `toml:"udp_port_max"`
	MaxParticipants     int      `toml:"max_participants"`
	OpusChannels        int      `toml:"opus_channels"`
	OpusFrameDurationMS int      `toml:"opus_frame_duration_ms"`
	OpusMaxBitrateBPS   int      `toml:"opus_max_bitrate_bps"`
	OpusDTX             bool     `toml:"opus_dtx"`
	OpusFEC             bool     `toml:"opus_fec"`
	ReconcileInterval   Duration `toml:"reconcile_interval"`
}

// AdminConfig controls the private metrics and pprof listener.
type AdminConfig struct {
	Enabled bool   `toml:"enabled"`
	Host    string `toml:"host"`
	Port    int    `toml:"port"`
	Token   string `toml:"token"`
	Pprof   bool   `toml:"pprof"`
}

// LuaConfig controls the sandboxed scripting runtime.
type LuaConfig struct {
	Enabled   bool `toml:"enabled"`
	TimeoutMS int  `toml:"timeout_ms"`
	MemoryMB  int  `toml:"memory_mb"`
}

// Config is the complete nest configuration.
type Config struct {
	Env             string        `toml:"env"`
	Host            string        `toml:"host"`
	Port            int           `toml:"port"`
	PublicURL       string        `toml:"public_url"`
	Name            string        `toml:"name"`
	Description     string        `toml:"description"`
	DataDir         string        `toml:"data_dir"`
	DBMaxConns      int           `toml:"db_max_conns"`
	DBBusyTimeout   Duration      `toml:"db_busy_timeout"`
	ShutdownTimeout Duration      `toml:"shutdown_timeout"`
	ReadTimeout     Duration      `toml:"read_timeout"`
	WriteTimeout    Duration      `toml:"write_timeout"`
	IdleTimeout     Duration      `toml:"idle_timeout"`
	LogLevel        string        `toml:"log_level"`
	LogFormat       string        `toml:"log_format"`
	Auth            AuthConfig    `toml:"auth"`
	Gateway         GatewayConfig `toml:"gateway"`
	Media           MediaConfig   `toml:"media"`
	Lua             LuaConfig     `toml:"lua"`
	Admin           AdminConfig   `toml:"admin"`
}

// Defaults returns the baseline configuration used before TOML and environment
// values are applied.
func Defaults() Config {
	return Config{
		Env:             "development",
		Host:            "0.0.0.0",
		Port:            8080,
		PublicURL:       "http://localhost:8080",
		Name:            "Huginn Nest",
		Description:     "A self-hosted Huginn community.",
		DataDir:         "./data",
		DBMaxConns:      4,
		DBBusyTimeout:   Duration(5 * time.Second),
		ShutdownTimeout: Duration(10 * time.Second),
		ReadTimeout:     Duration(10 * time.Second),
		WriteTimeout:    Duration(10 * time.Second),
		IdleTimeout:     Duration(60 * time.Second),
		LogLevel:        "info",
		LogFormat:       "text",
		Auth: AuthConfig{
			Registration:             RegistrationOpen,
			AccessTokenTTL:           Duration(15 * time.Minute),
			RefreshTokenTTL:          Duration(30 * 24 * time.Hour),
			ChallengeTTL:             Duration(60 * time.Second),
			RateLimitPerMinute:       30,
			RegistrationLimitPerHour: 20,
		},
		Gateway: GatewayConfig{
			HeartbeatInterval:       Duration(30 * time.Second),
			HeartbeatTimeout:        Duration(10 * time.Second),
			IdentifyTimeout:         Duration(10 * time.Second),
			ResumeWindow:            Duration(5 * time.Minute),
			MaxPayloadBytes:         1 << 20,
			ConnectionRatePerMinute: 60,
		},
		Media: MediaConfig{
			Enabled:             true,
			VideoEnabled:        true,
			TURNCredentialTTL:   Duration(time.Hour),
			MaxParticipants:     50,
			OpusChannels:        2,
			OpusFrameDurationMS: 20,
			OpusMaxBitrateBPS:   64000,
			OpusDTX:             true,
			OpusFEC:             true,
			ReconcileInterval:   Duration(30 * time.Second),
		},
		Lua: LuaConfig{
			Enabled:   false,
			TimeoutMS: 500,
			MemoryMB:  32,
		},
		Admin: AdminConfig{
			Enabled: false,
			Host:    "127.0.0.1",
			Port:    9090,
		},
	}
}

// Load builds a configuration from defaults, an optional TOML file, and
// HUGINN_* environment variables, in that order. An empty path skips the file.
func Load(path string) (Config, error) {
	cfg := Defaults()

	if path != "" {
		if _, err := toml.DecodeFile(path, &cfg); err != nil {
			return Config{}, fmt.Errorf("load config %s: %w", path, err)
		}
	}

	if err := applyEnv(&cfg); err != nil {
		return Config{}, err
	}
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/")
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) error {
	var errs []error

	setString := func(key string, dst *string) {
		if v, ok := os.LookupEnv(key); ok {
			*dst = v
		}
	}
	setInt := func(key string, dst *int) {
		v, ok := os.LookupEnv(key)
		if !ok {
			return
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be an integer: %w", key, err))
			return
		}
		*dst = n
	}
	setInt64 := func(key string, dst *int64) {
		v, ok := os.LookupEnv(key)
		if !ok {
			return
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be an integer: %w", key, err))
			return
		}
		*dst = n
	}
	setDuration := func(key string, dst *Duration) {
		v, ok := os.LookupEnv(key)
		if !ok {
			return
		}
		d, err := time.ParseDuration(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be a duration such as 30s: %w", key, err))
			return
		}
		*dst = Duration(d)
	}
	setBool := func(key string, dst *bool) {
		v, ok := os.LookupEnv(key)
		if !ok {
			return
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false: %w", key, err))
			return
		}
		*dst = b
	}
	setStrings := func(key string, dst *[]string) {
		v, ok := os.LookupEnv(key)
		if !ok {
			return
		}
		values := strings.Split(v, ",")
		result := make([]string, 0, len(values))
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value != "" {
				result = append(result, value)
			}
		}
		*dst = result
	}

	setString("HUGINN_ENV", &cfg.Env)
	setString("HUGINN_HOST", &cfg.Host)
	setInt("HUGINN_PORT", &cfg.Port)
	setString("HUGINN_PUBLIC_URL", &cfg.PublicURL)
	setString("HUGINN_NAME", &cfg.Name)
	setString("HUGINN_DESCRIPTION", &cfg.Description)
	setString("HUGINN_DATA_DIR", &cfg.DataDir)
	setInt("HUGINN_DB_MAX_CONNS", &cfg.DBMaxConns)
	setDuration("HUGINN_DB_BUSY_TIMEOUT", &cfg.DBBusyTimeout)
	setDuration("HUGINN_SHUTDOWN_TIMEOUT", &cfg.ShutdownTimeout)
	setDuration("HUGINN_READ_TIMEOUT", &cfg.ReadTimeout)
	setDuration("HUGINN_WRITE_TIMEOUT", &cfg.WriteTimeout)
	setDuration("HUGINN_IDLE_TIMEOUT", &cfg.IdleTimeout)
	setString("HUGINN_LOG_LEVEL", &cfg.LogLevel)
	setString("HUGINN_LOG_FORMAT", &cfg.LogFormat)

	setString("HUGINN_AUTH_REGISTRATION", &cfg.Auth.Registration)
	setDuration("HUGINN_AUTH_ACCESS_TOKEN_TTL", &cfg.Auth.AccessTokenTTL)
	setDuration("HUGINN_AUTH_REFRESH_TOKEN_TTL", &cfg.Auth.RefreshTokenTTL)
	setDuration("HUGINN_AUTH_CHALLENGE_TTL", &cfg.Auth.ChallengeTTL)
	setInt("HUGINN_AUTH_RATE_LIMIT_PER_MINUTE", &cfg.Auth.RateLimitPerMinute)
	setInt("HUGINN_AUTH_REGISTRATION_LIMIT_PER_HOUR", &cfg.Auth.RegistrationLimitPerHour)

	setDuration("HUGINN_GATEWAY_HEARTBEAT_INTERVAL", &cfg.Gateway.HeartbeatInterval)
	setDuration("HUGINN_GATEWAY_HEARTBEAT_TIMEOUT", &cfg.Gateway.HeartbeatTimeout)
	setDuration("HUGINN_GATEWAY_IDENTIFY_TIMEOUT", &cfg.Gateway.IdentifyTimeout)
	setDuration("HUGINN_GATEWAY_RESUME_WINDOW", &cfg.Gateway.ResumeWindow)
	setInt64("HUGINN_GATEWAY_MAX_PAYLOAD_BYTES", &cfg.Gateway.MaxPayloadBytes)
	setInt("HUGINN_GATEWAY_CONNECTION_RATE_PER_MINUTE", &cfg.Gateway.ConnectionRatePerMinute)

	setBool("HUGINN_MEDIA_ENABLED", &cfg.Media.Enabled)
	setBool("HUGINN_MEDIA_VIDEO_ENABLED", &cfg.Media.VideoEnabled)
	setStrings("HUGINN_MEDIA_STUN_URLS", &cfg.Media.STUNURLs)
	setStrings("HUGINN_MEDIA_TURN_URLS", &cfg.Media.TURNURLs)
	setString("HUGINN_MEDIA_TURN_SECRET", &cfg.Media.TURNSecret)
	setDuration("HUGINN_MEDIA_TURN_CREDENTIAL_TTL", &cfg.Media.TURNCredentialTTL)
	setString("HUGINN_MEDIA_PUBLIC_IP", &cfg.Media.PublicIP)
	setInt("HUGINN_MEDIA_UDP_PORT_MIN", &cfg.Media.UDPPortMin)
	setInt("HUGINN_MEDIA_UDP_PORT_MAX", &cfg.Media.UDPPortMax)
	setInt("HUGINN_MEDIA_MAX_PARTICIPANTS", &cfg.Media.MaxParticipants)
	setInt("HUGINN_MEDIA_OPUS_CHANNELS", &cfg.Media.OpusChannels)
	setInt("HUGINN_MEDIA_OPUS_FRAME_DURATION_MS", &cfg.Media.OpusFrameDurationMS)
	setInt("HUGINN_MEDIA_OPUS_MAX_BITRATE_BPS", &cfg.Media.OpusMaxBitrateBPS)
	setBool("HUGINN_MEDIA_OPUS_DTX", &cfg.Media.OpusDTX)
	setBool("HUGINN_MEDIA_OPUS_FEC", &cfg.Media.OpusFEC)
	setDuration("HUGINN_MEDIA_RECONCILE_INTERVAL", &cfg.Media.ReconcileInterval)

	setBool("HUGINN_LUA_ENABLED", &cfg.Lua.Enabled)
	setInt("HUGINN_LUA_TIMEOUT_MS", &cfg.Lua.TimeoutMS)
	setInt("HUGINN_LUA_MEMORY_MB", &cfg.Lua.MemoryMB)

	setBool("HUGINN_ADMIN_ENABLED", &cfg.Admin.Enabled)
	setString("HUGINN_ADMIN_HOST", &cfg.Admin.Host)
	setInt("HUGINN_ADMIN_PORT", &cfg.Admin.Port)
	setString("HUGINN_ADMIN_TOKEN", &cfg.Admin.Token)
	setBool("HUGINN_ADMIN_PPROF", &cfg.Admin.Pprof)

	return errors.Join(errs...)
}

// Validate rejects configurations the server cannot safely run with.
func (c Config) Validate() error {
	var errs []error

	if c.Port < 1 || c.Port > 65535 {
		errs = append(errs, fmt.Errorf("port must be between 1 and 65535, got %d", c.Port))
	}
	if strings.TrimSpace(c.Name) == "" {
		errs = append(errs, errors.New("name must not be empty"))
	}
	if len(c.Name) > 100 {
		errs = append(errs, errors.New("name must be at most 100 characters"))
	}
	if len(c.Description) > 2000 {
		errs = append(errs, errors.New("description must be at most 2000 characters"))
	}
	if err := validatePublicURL(c.PublicURL); err != nil {
		errs = append(errs, err)
	}
	if strings.TrimSpace(c.DataDir) == "" {
		errs = append(errs, errors.New("data_dir must not be empty"))
	}
	if c.DBMaxConns < 1 || c.DBMaxConns > 32 {
		errs = append(errs, errors.New("db_max_conns must be between 1 and 32"))
	}
	if c.DBBusyTimeout <= 0 {
		errs = append(errs, errors.New("db_busy_timeout must be positive"))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("shutdown_timeout must be positive"))
	}
	if c.ReadTimeout < 0 || c.WriteTimeout < 0 || c.IdleTimeout < 0 {
		errs = append(errs, errors.New("read, write, and idle timeouts must not be negative"))
	}
	if _, err := ParseLogLevel(c.LogLevel); err != nil {
		errs = append(errs, err)
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		errs = append(errs, fmt.Errorf("log_format must be text or json, got %q", c.LogFormat))
	}

	switch c.Auth.Registration {
	case RegistrationOpen, RegistrationInvite, RegistrationClosed:
	default:
		errs = append(errs, fmt.Errorf(
			"auth.registration must be %q, %q, or %q, got %q",
			RegistrationOpen, RegistrationInvite, RegistrationClosed, c.Auth.Registration,
		))
	}
	if c.Auth.AccessTokenTTL <= 0 {
		errs = append(errs, errors.New("auth.access_token_ttl must be positive"))
	}
	if c.Auth.RefreshTokenTTL <= 0 {
		errs = append(errs, errors.New("auth.refresh_token_ttl must be positive"))
	}
	if c.Auth.AccessTokenTTL > 0 && c.Auth.RefreshTokenTTL > 0 &&
		c.Auth.AccessTokenTTL >= c.Auth.RefreshTokenTTL {
		errs = append(errs, errors.New("auth.access_token_ttl must be shorter than auth.refresh_token_ttl"))
	}
	if c.Auth.ChallengeTTL.Std() < time.Second || c.Auth.ChallengeTTL.Std() > 10*time.Minute {
		errs = append(errs, errors.New("auth.challenge_ttl must be between 1s and 10m"))
	}
	if c.Auth.RateLimitPerMinute < 0 {
		errs = append(errs, errors.New("auth.rate_limit_per_minute must not be negative"))
	}
	if c.Auth.RegistrationLimitPerHour < 0 {
		errs = append(errs, errors.New("auth.registration_limit_per_hour must not be negative"))
	}

	if c.Gateway.HeartbeatInterval.Std() < time.Second {
		errs = append(errs, errors.New("gateway.heartbeat_interval must be at least 1s"))
	}
	if c.Gateway.HeartbeatTimeout.Std() < time.Second {
		errs = append(errs, errors.New("gateway.heartbeat_timeout must be at least 1s"))
	}
	if c.Gateway.HeartbeatTimeout.Std() > c.Gateway.HeartbeatInterval.Std() {
		errs = append(errs, errors.New("gateway.heartbeat_timeout must not exceed gateway.heartbeat_interval"))
	}
	if c.Gateway.IdentifyTimeout.Std() <= 0 || c.Gateway.IdentifyTimeout.Std() > 10*time.Second {
		errs = append(errs, errors.New("gateway.identify_timeout must be between 1ns and 10s"))
	}
	if c.Gateway.ResumeWindow.Std() < 5*time.Minute {
		errs = append(errs, errors.New("gateway.resume_window must be at least 5m"))
	}
	if c.Gateway.MaxPayloadBytes < 1024 || c.Gateway.MaxPayloadBytes > 16<<20 {
		errs = append(errs, errors.New("gateway.max_payload_bytes must be between 1024 and 16777216"))
	}
	if c.Gateway.ConnectionRatePerMinute < 0 {
		errs = append(errs, errors.New("gateway.connection_rate_per_minute must not be negative"))
	}

	if err := validateMedia(c.Media); err != nil {
		errs = append(errs, err)
	}
	if err := validateLua(c.Lua); err != nil {
		errs = append(errs, err)
	}
	if err := validateAdmin(c.Admin); err != nil {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

func validateAdmin(admin AdminConfig) error {
	if !admin.Enabled {
		return nil
	}
	var errs []error
	host := strings.TrimSpace(admin.Host)
	if host == "" {
		errs = append(errs, errors.New("admin.host must not be empty"))
	}
	if admin.Port < 1 || admin.Port > 65535 {
		errs = append(errs, errors.New("admin.port must be between 1 and 65535"))
	}
	if len(admin.Token) > 0 && len(admin.Token) < 16 {
		errs = append(errs, errors.New("admin.token must be at least 16 characters"))
	}
	if host != "" && !isLoopbackHost(host) && admin.Token == "" {
		errs = append(errs, errors.New("admin.token is required when admin.host is not loopback"))
	}
	return errors.Join(errs...)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validateLua(lua LuaConfig) error {
	var errs []error
	if lua.TimeoutMS < 50 || lua.TimeoutMS > 5000 {
		errs = append(errs, errors.New("lua.timeout_ms must be between 50 and 5000"))
	}
	if lua.MemoryMB < 8 || lua.MemoryMB > 256 {
		errs = append(errs, errors.New("lua.memory_mb must be between 8 and 256"))
	}
	return errors.Join(errs...)
}

func validateMedia(media MediaConfig) error {
	var errs []error
	for _, raw := range media.STUNURLs {
		if !strings.HasPrefix(raw, "stun:") && !strings.HasPrefix(raw, "stuns:") {
			errs = append(errs, fmt.Errorf("media.stun_urls entry %q must use a stun scheme", raw))
		}
	}
	for _, raw := range media.TURNURLs {
		if !strings.HasPrefix(raw, "turn:") && !strings.HasPrefix(raw, "turns:") {
			errs = append(errs, fmt.Errorf("media.turn_urls entry %q must use a turn scheme", raw))
		}
	}
	if len(media.TURNURLs) > 0 {
		if len(media.TURNSecret) < 16 {
			errs = append(errs, errors.New("media.turn_secret must be at least 16 characters when turn_urls is set"))
		}
		if media.TURNCredentialTTL.Std() <= 0 {
			errs = append(errs, errors.New("media.turn_credential_ttl must be positive"))
		}
	}
	if media.PublicIP != "" && net.ParseIP(media.PublicIP) == nil {
		errs = append(errs, fmt.Errorf("media.public_ip must be an IP address, got %q", media.PublicIP))
	}
	if (media.UDPPortMin == 0) != (media.UDPPortMax == 0) {
		errs = append(errs, errors.New("media.udp_port_min and media.udp_port_max must both be set or both be zero"))
	}
	if media.UDPPortMin != 0 {
		if media.UDPPortMin < 1024 || media.UDPPortMin > 65535 {
			errs = append(errs, errors.New("media.udp_port_min must be between 1024 and 65535"))
		}
		if media.UDPPortMax < media.UDPPortMin || media.UDPPortMax > 65535 {
			errs = append(errs, errors.New("media.udp_port_max must be between udp_port_min and 65535"))
		}
	}
	if media.MaxParticipants < 2 || media.MaxParticipants > 1000 {
		errs = append(errs, errors.New("media.max_participants must be between 2 and 1000"))
	}
	if media.OpusChannels != 1 && media.OpusChannels != 2 {
		errs = append(errs, errors.New("media.opus_channels must be 1 or 2"))
	}
	switch media.OpusFrameDurationMS {
	case 10, 20, 40, 60:
	default:
		errs = append(errs, errors.New("media.opus_frame_duration_ms must be 10, 20, 40, or 60"))
	}
	if media.OpusMaxBitrateBPS < 6000 || media.OpusMaxBitrateBPS > 510000 {
		errs = append(errs, errors.New("media.opus_max_bitrate_bps must be between 6000 and 510000"))
	}
	if media.ReconcileInterval.Std() <= 0 {
		errs = append(errs, errors.New("media.reconcile_interval must be positive"))
	}
	return errors.Join(errs...)
}

// Address returns the host:port the server binds to.
func (c Config) Address() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// AdminAddress returns the host:port the admin listener binds to.
func (c Config) AdminAddress() string {
	return fmt.Sprintf("%s:%d", c.Admin.Host, c.Admin.Port)
}

func validatePublicURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("public_url is not a valid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("public_url must use http or https")
	}
	if u.Host == "" {
		return errors.New("public_url must include a host")
	}
	if u.User != nil {
		return errors.New("public_url must not include user information")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("public_url must not include a query or fragment")
	}
	return nil
}

// DatabasePath returns the SQLite database path inside the data directory.
func (c Config) DatabasePath() string {
	return filepath.Join(c.DataDir, "nest.db")
}

// NestKeyPath returns the nest identity key path.
func (c Config) NestKeyPath() string {
	return filepath.Join(c.DataDir, "nest_ed25519.key")
}

// AuthKeyPath returns the dedicated access-token signing key path.
func (c Config) AuthKeyPath() string {
	return filepath.Join(c.DataDir, "auth_ed25519.key")
}
