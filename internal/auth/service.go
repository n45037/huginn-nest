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

package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/invite"
	"github.com/huginn/huginn-nest/internal/nestkey"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	challengeBytes = 32
	refreshBytes   = 32
	usernameMin    = 2
	usernameMax    = 32
	displayNameMax = 64
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_.-]{0,30}[a-z0-9])?$`)

// Store is the auth persistence surface. *store.Store implements it.
type Store interface {
	CreateAuthChallenge(ctx context.Context, challenge store.AuthChallenge) error
	PruneAuthChallenges(ctx context.Context, before time.Time) error
	ConsumeAuthChallenge(ctx context.Context, challenge, publicKey, nestID string, now time.Time) (bool, error)
	RegisterUser(ctx context.Context, input store.NewUser) (store.User, error)
	UserByPublicKey(ctx context.Context, publicKey string) (store.User, error)
	CreateAuthSession(ctx context.Context, family store.TokenFamily, token store.RefreshToken) error
	RotateRefreshToken(ctx context.Context, input store.RotateRefreshTokenParams) (store.RefreshRotation, error)
	RevokeRefreshToken(ctx context.Context, tokenHash []byte, now time.Time) error
	AuthPrincipal(ctx context.Context, userID, familyID string, now time.Time) (store.User, error)
	InsertAuthAudit(ctx context.Context, entry store.AuthAudit) error
}

// Config configures the auth service.
type Config struct {
	NestID                   string
	RegistrationOpen         bool
	InviteRequired           bool
	AccessTokenTTL           time.Duration
	RefreshTokenTTL          time.Duration
	ChallengeTTL             time.Duration
	RateLimitPerMinute       int
	RegistrationLimitPerHour int
	Key                      *nestkey.Keypair
	Store                    Store
	Now                      func() time.Time
	Logger                   *slog.Logger
}

// Service owns registration, challenge verification, and token issuance.
type Service struct {
	nestID                   string
	registrationOpen         bool
	inviteRequired           bool
	accessTTL                time.Duration
	refreshTTL               time.Duration
	challengeTTL             time.Duration
	rateLimitPerMinute       int
	registrationLimitPerHour int
	key                      *nestkey.Keypair
	store                    Store
	now                      func() time.Time
	logger                   *slog.Logger

	limiter *limiter
}

// Challenge is an issued single-use challenge.
type Challenge struct {
	NestID    string
	Challenge string
	ExpiresAt time.Time
}

// RegisterInput is the validated register request.
type RegisterInput struct {
	PublicKey   string
	Challenge   string
	Signature   string
	Username    string
	DisplayName string
	InviteCode  string
}

// VerifyInput is the verified challenge request.
type VerifyInput struct {
	PublicKey string
	Challenge string
	Signature string
}

// UserSummary is the protocol UserSummary shape.
type UserSummary struct {
	ID          string
	DisplayName string
	AvatarURL   *string
	CreatedAt   time.Time
}

// TokenPair is the protocol token pair shape.
type TokenPair struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
	User             UserSummary
}

// Principal is an authenticated REST caller.
type Principal struct {
	User     store.User
	FamilyID string
}

// New builds the auth service.
func New(cfg Config) (*Service, error) {
	if strings.TrimSpace(cfg.NestID) == "" {
		return nil, errors.New("auth: nest id is required")
	}
	if cfg.RegistrationOpen && cfg.InviteRequired {
		return nil, errors.New("auth: registration cannot be open and invite-only at the same time")
	}
	if cfg.Key == nil {
		return nil, errors.New("auth: signing key is required")
	}
	if cfg.Store == nil {
		return nil, errors.New("auth: store is required")
	}
	if cfg.AccessTokenTTL <= 0 || cfg.RefreshTokenTTL <= 0 || cfg.ChallengeTTL <= 0 {
		return nil, errors.New("auth: token and challenge lifetimes must be positive")
	}
	if cfg.AccessTokenTTL >= cfg.RefreshTokenTTL {
		return nil, errors.New("auth: access token lifetime must be shorter than refresh token lifetime")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		nestID:                   cfg.NestID,
		registrationOpen:         cfg.RegistrationOpen,
		inviteRequired:           cfg.InviteRequired,
		accessTTL:                cfg.AccessTokenTTL,
		refreshTTL:               cfg.RefreshTokenTTL,
		challengeTTL:             cfg.ChallengeTTL,
		rateLimitPerMinute:       cfg.RateLimitPerMinute,
		registrationLimitPerHour: cfg.RegistrationLimitPerHour,
		key:                      cfg.Key,
		store:                    cfg.Store,
		now:                      cfg.Now,
		logger:                   logger,
		limiter:                  newLimiter(cfg.Now),
	}, nil
}

// Challenge issues a 32-byte single-use challenge bound to the public key and
// nest.
func (s *Service) Challenge(ctx context.Context, publicKey, source, requestID string) (Challenge, error) {
	if _, err := decodePublicKey(publicKey); err != nil {
		return Challenge{}, invalidField("public_key", "must be a raw 32-byte base64url Ed25519 public key")
	}
	if err := s.allow(source, "challenge", s.rateLimitPerMinute, time.Minute); err != nil {
		s.audit(ctx, requestID, "challenge", "failure", "", "rate_limited")
		return Challenge{}, err
	}
	if err := s.allowKey(publicKey, "challenge", s.rateLimitPerMinute, time.Minute); err != nil {
		s.audit(ctx, requestID, "challenge", "failure", "", "rate_limited")
		return Challenge{}, err
	}

	raw := make([]byte, challengeBytes)
	if _, err := rand.Read(raw); err != nil {
		return Challenge{}, withCause(ErrInternal, err)
	}
	value := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC().Truncate(time.Millisecond)
	expires := now.Add(s.challengeTTL)

	if err := s.store.CreateAuthChallenge(ctx, store.AuthChallenge{
		Challenge: value,
		PublicKey: publicKey,
		NestID:    s.nestID,
		CreatedAt: now,
		ExpiresAt: expires,
	}); err != nil {
		return Challenge{}, withCause(ErrInternal, err)
	}
	if err := s.store.PruneAuthChallenges(ctx, now.Add(-time.Hour)); err != nil {
		s.logger.Warn("prune auth challenges failed", "error", err)
	}
	s.audit(ctx, requestID, "challenge", "success", "", "")

	return Challenge{NestID: s.nestID, Challenge: value, ExpiresAt: expires}, nil
}

// Register verifies the challenge signature and creates the account.
func (s *Service) Register(ctx context.Context, input RegisterInput, source, requestID string) (TokenPair, error) {
	publicKey, err := decodePublicKey(input.PublicKey)
	if err != nil {
		return TokenPair{}, invalidField("public_key", "must be a raw 32-byte base64url Ed25519 public key")
	}
	if err := validateChallenge(input.Challenge); err != nil {
		return TokenPair{}, invalidField("challenge", "must be a 32-byte base64url challenge")
	}
	signature, err := decodeSignature(input.Signature)
	if err != nil {
		return TokenPair{}, invalidField("signature", "must be a raw 64-byte base64url Ed25519 signature")
	}
	username, err := normalizeUsername(input.Username)
	if err != nil {
		return TokenPair{}, err
	}
	displayName, err := normalizeDisplayName(input.DisplayName, username)
	if err != nil {
		return TokenPair{}, err
	}
	if !s.registrationOpen && !s.inviteRequired {
		s.audit(ctx, requestID, "register", "failure", "", "registration_closed")
		return TokenPair{}, registrationClosed()
	}
	var inviteHash []byte
	if s.inviteRequired {
		code := invite.Normalize(input.InviteCode)
		if code == "" {
			s.audit(ctx, requestID, "register", "failure", "", "registration_closed")
			return TokenPair{}, registrationClosed()
		}
		inviteHash = invite.Hash(code)
	}
	if err := s.allow(source, "register", s.registrationLimitPerHour, time.Hour); err != nil {
		s.audit(ctx, requestID, "register", "failure", "", "rate_limited")
		return TokenPair{}, err
	}
	if err := s.allowKey(input.PublicKey, "register", s.registrationLimitPerHour, time.Hour); err != nil {
		s.audit(ctx, requestID, "register", "failure", "", "rate_limited")
		return TokenPair{}, err
	}
	if !ed25519.Verify(publicKey, canonicalAuthBytes(s.nestID, input.Challenge), signature) {
		s.audit(ctx, requestID, "register", "failure", "", "invalid_signature")
		return TokenPair{}, ErrInvalidSignature
	}

	userID, err := id.New("usr")
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	user, err := s.store.RegisterUser(ctx, store.NewUser{
		ID:          userID,
		PublicKey:   input.PublicKey,
		Username:    username,
		DisplayName: displayName,
		Challenge:   input.Challenge,
		NestID:      s.nestID,
		Now:         s.now().UTC().Truncate(time.Millisecond),
		InviteHash:  inviteHash,
	})
	if err != nil {
		s.audit(ctx, requestID, "register", "failure", "", "store_rejected")
		return TokenPair{}, mapStoreError(err)
	}

	pair, err := s.issueSession(ctx, user)
	if err != nil {
		s.audit(ctx, requestID, "register", "failure", user.ID, "token_issue_failed")
		return TokenPair{}, err
	}
	detail := "open"
	if s.inviteRequired {
		detail = "invite"
	}
	s.audit(ctx, requestID, "register", "success", user.ID, detail)
	return pair, nil
}

// Verify authenticates an existing account and issues a token pair.
func (s *Service) Verify(ctx context.Context, input VerifyInput, source, requestID string) (TokenPair, error) {
	publicKey, err := decodePublicKey(input.PublicKey)
	if err != nil {
		return TokenPair{}, invalidField("public_key", "must be a raw 32-byte base64url Ed25519 public key")
	}
	if err := validateChallenge(input.Challenge); err != nil {
		return TokenPair{}, invalidField("challenge", "must be a 32-byte base64url challenge")
	}
	signature, err := decodeSignature(input.Signature)
	if err != nil {
		return TokenPair{}, invalidField("signature", "must be a raw 64-byte base64url Ed25519 signature")
	}
	if err := s.allow(source, "verify", s.rateLimitPerMinute, time.Minute); err != nil {
		s.audit(ctx, requestID, "verify", "failure", "", "rate_limited")
		return TokenPair{}, err
	}
	if err := s.allowKey(input.PublicKey, "verify", s.rateLimitPerMinute, time.Minute); err != nil {
		s.audit(ctx, requestID, "verify", "failure", "", "rate_limited")
		return TokenPair{}, err
	}
	if !ed25519.Verify(publicKey, canonicalAuthBytes(s.nestID, input.Challenge), signature) {
		s.audit(ctx, requestID, "verify", "failure", "", "invalid_signature")
		return TokenPair{}, ErrInvalidSignature
	}

	used, err := s.store.ConsumeAuthChallenge(ctx, input.Challenge, input.PublicKey, s.nestID, s.now().UTC().Truncate(time.Millisecond))
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	if !used {
		s.audit(ctx, requestID, "verify", "failure", "", "challenge_expired")
		return TokenPair{}, ErrChallengeExpired
	}

	user, err := s.store.UserByPublicKey(ctx, input.PublicKey)
	if errors.Is(err, store.ErrNotFound) {
		s.audit(ctx, requestID, "verify", "failure", "", "not_registered")
		return TokenPair{}, ErrNotRegistered
	}
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	if user.Banned(s.now().UTC().Truncate(time.Millisecond)) {
		s.audit(ctx, requestID, "verify", "failure", user.ID, "banned")
		return TokenPair{}, ErrForbidden
	}

	pair, err := s.issueSession(ctx, user)
	if err != nil {
		s.audit(ctx, requestID, "verify", "failure", user.ID, "token_issue_failed")
		return TokenPair{}, err
	}
	s.audit(ctx, requestID, "verify", "success", user.ID, "")
	return pair, nil
}

// Authenticate validates a REST Authorization header and returns the caller.
func (s *Service) Authenticate(ctx context.Context, authorization, requestID string) (Principal, error) {
	raw, err := bearerToken(authorization)
	if err != nil {
		return Principal{}, ErrUnauthorized
	}
	claims, err := parseAccessToken(s.key, raw, s.nestID, s.now().UTC().Truncate(time.Millisecond))
	if err != nil {
		return Principal{}, err
	}

	user, err := s.store.AuthPrincipal(ctx, claims.Subject, claims.Family, s.now().UTC().Truncate(time.Millisecond))
	if errors.Is(err, store.ErrTokenRevoked) {
		s.audit(ctx, requestID, "authorize", "failure", claims.Subject, "token_revoked")
		return Principal{}, ErrTokenRevoked
	}
	if errors.Is(err, store.ErrBanned) {
		s.audit(ctx, requestID, "authorize", "failure", claims.Subject, "banned")
		return Principal{}, ErrForbidden
	}
	if err != nil {
		return Principal{}, withCause(ErrInternal, err)
	}
	return Principal{User: user, FamilyID: claims.Family}, nil
}

// Refresh rotates a refresh token and issues a new token pair. Reuse of a
// rotated token revokes the whole family.
func (s *Service) Refresh(ctx context.Context, refreshToken, source, requestID string) (TokenPair, error) {
	if len(refreshToken) < 16 || len(refreshToken) > maxTokenLength {
		s.audit(ctx, requestID, "refresh", "failure", "", "invalid_token")
		return TokenPair{}, invalidField("refresh_token", "must be 16-4096 characters")
	}
	if err := s.allow(source, "refresh", s.rateLimitPerMinute, time.Minute); err != nil {
		s.audit(ctx, requestID, "refresh", "failure", "", "rate_limited")
		return TokenPair{}, err
	}

	now := s.now().UTC().Truncate(time.Millisecond)
	refreshID, err := id.New("rtk")
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	replacement, err := randomToken(refreshBytes)
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	refreshExpiry := now.Add(s.refreshTTL).Truncate(time.Millisecond)

	rotation, err := s.store.RotateRefreshToken(ctx, store.RotateRefreshTokenParams{
		OldHash:      hashToken(refreshToken),
		NewID:        refreshID,
		NewHash:      hashToken(replacement),
		NewExpiresAt: refreshExpiry,
		Now:          now,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrTokenRevoked):
			s.audit(ctx, requestID, "refresh", "failure", "", "token_revoked_or_reused")
			return TokenPair{}, ErrTokenRevoked
		case errors.Is(err, store.ErrTokenExpired):
			s.audit(ctx, requestID, "refresh", "failure", "", "token_expired")
			return TokenPair{}, ErrTokenExpired
		case errors.Is(err, store.ErrBanned):
			s.audit(ctx, requestID, "refresh", "failure", "", "banned")
			return TokenPair{}, ErrForbidden
		default:
			return TokenPair{}, withCause(ErrInternal, err)
		}
	}

	pair, err := s.buildPair(rotation.User, rotation.FamilyID, replacement, refreshExpiry, now)
	if err != nil {
		s.audit(ctx, requestID, "refresh", "failure", rotation.User.ID, "token_issue_failed")
		return TokenPair{}, err
	}
	s.audit(ctx, requestID, "refresh", "success", rotation.User.ID, "")
	return pair, nil
}

// Logout revokes the presented refresh token. It is idempotent for any
// well-formed token, including unknown or already-revoked tokens.
func (s *Service) Logout(ctx context.Context, refreshToken, source, requestID string) error {
	if len(refreshToken) < 16 || len(refreshToken) > maxTokenLength {
		return invalidField("refresh_token", "must be 16-4096 characters")
	}
	if err := s.allow(source, "logout", s.rateLimitPerMinute, time.Minute); err != nil {
		s.audit(ctx, requestID, "logout", "failure", "", "rate_limited")
		return err
	}
	if err := s.store.RevokeRefreshToken(ctx, hashToken(refreshToken), s.now().UTC()); err != nil {
		return withCause(ErrInternal, err)
	}
	s.audit(ctx, requestID, "logout", "success", "", "")
	return nil
}

// CheckSession validates that an authenticated gateway session is still
// allowed to receive events. It deliberately ignores access-token expiry: a
// live gateway session stays open until the token is revoked or the user is
// banned.
func (s *Service) CheckSession(ctx context.Context, userID, familyID string) (Principal, error) {
	if userID == "" || familyID == "" {
		return Principal{}, ErrUnauthorized
	}
	user, err := s.store.AuthPrincipal(ctx, userID, familyID, s.now().UTC().Truncate(time.Millisecond))
	switch {
	case errors.Is(err, store.ErrTokenRevoked):
		return Principal{}, ErrTokenRevoked
	case errors.Is(err, store.ErrBanned):
		return Principal{}, ErrForbidden
	case err != nil:
		return Principal{}, withCause(ErrInternal, err)
	default:
		return Principal{User: user, FamilyID: familyID}, nil
	}
}

func (s *Service) issueSession(ctx context.Context, user store.User) (TokenPair, error) {
	now := s.now().UTC().Truncate(time.Millisecond)
	familyID, err := id.New("fam")
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	refreshID, err := id.New("rtk")
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	refreshToken, err := randomToken(refreshBytes)
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}
	refreshExpiry := now.Add(s.refreshTTL).Truncate(time.Millisecond)

	if err := s.store.CreateAuthSession(ctx, store.TokenFamily{
		ID:        familyID,
		UserID:    user.ID,
		CreatedAt: now,
	}, store.RefreshToken{
		ID:        refreshID,
		FamilyID:  familyID,
		UserID:    user.ID,
		TokenHash: hashToken(refreshToken),
		CreatedAt: now,
		ExpiresAt: refreshExpiry,
	}); err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}

	return s.buildPair(user, familyID, refreshToken, refreshExpiry, now)
}

func (s *Service) buildPair(user store.User, familyID, refreshToken string, refreshExpiry, now time.Time) (TokenPair, error) {
	accessExpiry := time.Unix(now.Add(s.accessTTL).Unix(), 0).UTC()
	accessToken, err := signAccessToken(s.key, accessClaims{
		Issuer:    s.nestID,
		Subject:   user.ID,
		Family:    familyID,
		IssuedAt:  now.Unix(),
		ExpiresAt: accessExpiry.Unix(),
	})
	if err != nil {
		return TokenPair{}, withCause(ErrInternal, err)
	}

	return TokenPair{
		AccessToken:      accessToken,
		AccessExpiresAt:  accessExpiry,
		RefreshToken:     refreshToken,
		RefreshExpiresAt: refreshExpiry,
		User: UserSummary{
			ID:          user.ID,
			DisplayName: user.DisplayName,
			AvatarURL:   user.AvatarURL,
			CreatedAt:   user.CreatedAt,
		},
	}, nil
}

func (s *Service) audit(ctx context.Context, requestID, event, outcome, userID, detail string) {
	err := s.store.InsertAuthAudit(ctx, store.AuthAudit{
		Event:     event,
		Outcome:   outcome,
		UserID:    userID,
		RequestID: requestID,
		Detail:    detail,
		CreatedAt: s.now().UTC(),
	})
	if err != nil {
		s.logger.Warn("auth audit write failed", "event", event, "outcome", outcome, "error", err)
	}
}

func canonicalAuthBytes(nestID, challenge string) []byte {
	return []byte("HUGINN-AUTH-V1\n" + nestID + "\n" + challenge)
}

func decodePublicKey(raw string) (ed25519.PublicKey, error) {
	if len(raw) != 43 {
		return nil, errors.New("wrong public key length")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, errors.New("invalid public key encoding")
	}
	if base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return nil, errors.New("public key is not canonical base64url")
	}
	return ed25519.PublicKey(decoded), nil
}

func decodeSignature(raw string) ([]byte, error) {
	if len(raw) != 86 {
		return nil, errors.New("wrong signature length")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(decoded) != ed25519.SignatureSize {
		return nil, errors.New("invalid signature encoding")
	}
	if base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return nil, errors.New("signature is not canonical base64url")
	}
	return decoded, nil
}

func validateChallenge(raw string) error {
	if len(raw) != 43 {
		return errors.New("wrong challenge length")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(decoded) != challengeBytes {
		return errors.New("invalid challenge encoding")
	}
	if base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return errors.New("challenge is not canonical base64url")
	}
	return nil
}

func normalizeUsername(raw string) (string, error) {
	username := strings.ToLower(strings.TrimSpace(raw))
	count := utf8.RuneCountInString(username)
	if count < usernameMin || count > usernameMax || !usernamePattern.MatchString(username) {
		return "", invalidField("username", "must be 2-32 lowercase letters, digits, dots, dashes, or underscores")
	}
	return username, nil
}

func normalizeDisplayName(raw, fallback string) (string, error) {
	display := strings.TrimSpace(raw)
	if display == "" {
		display = fallback
	}
	if count := utf8.RuneCountInString(display); count < 1 || count > displayNameMax {
		return "", invalidField("display_name", "must be 1-64 characters")
	}
	return display, nil
}

func randomToken(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func bearerToken(header string) (string, error) {
	fields := strings.Fields(header)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || fields[1] == "" {
		return "", errors.New("malformed authorization header")
	}
	if len(fields[1]) > maxTokenLength {
		return "", errors.New("token too long")
	}
	return fields[1], nil
}

func invalidField(field, reason string) *Error {
	return &Error{
		Code:    "invalid_request",
		Status:  400,
		Message: "The request body is invalid.",
		Details: map[string]any{"field": field, "reason": reason},
	}
}

func registrationClosed() *Error {
	return &Error{
		Code:    "registration_closed",
		Status:  403,
		Message: "Registration is closed on this nest.",
		Details: map[string]any{"invite_required": true},
	}
}

func mapStoreError(err error) error {
	switch {
	case errors.Is(err, store.ErrChallengeExpired):
		return ErrChallengeExpired
	case errors.Is(err, store.ErrPublicKeyRegistered):
		return ErrAlreadyRegistered
	case errors.Is(err, store.ErrUsernameTaken):
		return ErrUsernameTaken
	case errors.Is(err, store.ErrInvalidInvite):
		return ErrInvalidInvite
	case errors.Is(err, store.ErrTokenRevoked):
		return ErrTokenRevoked
	case errors.Is(err, store.ErrTokenExpired):
		return ErrTokenExpired
	case errors.Is(err, store.ErrBanned):
		return ErrForbidden
	case errors.Is(err, store.ErrNotFound):
		return ErrNotRegistered
	default:
		return withCause(ErrInternal, err)
	}
}
