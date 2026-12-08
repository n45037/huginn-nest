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

	return errors.Join(errs...)
}

// Address returns the host:port the server binds to.
func (c Config) Address() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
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
