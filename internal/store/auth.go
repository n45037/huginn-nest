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

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

// Auth store errors. Callers map these to protocol error codes; none of them
// should leak SQL detail to clients.
var (
	ErrNotFound            = errors.New("store: not found")
	ErrChallengeExpired    = errors.New("store: challenge expired, used, or unknown")
	ErrPublicKeyRegistered = errors.New("store: public key already registered")
	ErrUsernameTaken       = errors.New("store: username already taken")
	ErrTokenRevoked        = errors.New("store: token revoked")
	ErrTokenExpired        = errors.New("store: token expired")
	ErrBanned              = errors.New("store: user is banned")
)

const userColumns = `u.id, u.public_key, u.username, u.display_name, u.avatar_url,
	u.created_at, u.updated_at, u.banned_until, u.is_owner`

// User is a registered nest account. The public key is never exposed through
// the REST API.
type User struct {
	ID          string
	PublicKey   string
	Username    string
	DisplayName string
	AvatarURL   *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	BannedUntil *time.Time
	IsOwner     bool
}

// Banned reports whether the account is banned at now.
func (u User) Banned(now time.Time) bool {
	return u.BannedUntil != nil && u.BannedUntil.After(now)
}

// NewUser is the input to RegisterUser.
type NewUser struct {
	ID          string
	PublicKey   string
	Username    string
	DisplayName string
	AvatarURL   *string
	Challenge   string
	NestID      string
	Now         time.Time
	// InviteHash is the SHA-256 digest of the redeemed invite code. A non-empty
	// value consumes one use of a matching active invite in the registration
	// transaction.
	InviteHash []byte
}

// AuthChallenge is a single-use challenge bound to a public key and nest.
type AuthChallenge struct {
	Challenge string
	PublicKey string
	NestID    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// TokenFamily groups a refresh-token rotation chain.
type TokenFamily struct {
	ID        string
	UserID    string
	CreatedAt time.Time
}

// RefreshToken is one hashed refresh token in a family.
type RefreshToken struct {
	ID            string
	FamilyID      string
	UserID        string
	TokenHash     []byte
	CreatedAt     time.Time
	ExpiresAt     time.Time
	RevokedAt     *time.Time
	RevokedReason string
	RotatedFrom   *string
}

// RotateRefreshTokenParams describes one refresh rotation.
type RotateRefreshTokenParams struct {
	OldHash      []byte
	NewID        string
	NewHash      []byte
	NewExpiresAt time.Time
	Now          time.Time
}

// RefreshRotation is the result of a successful rotation.
type RefreshRotation struct {
	User     User
	FamilyID string
}

// AuthAudit is one authentication audit row. It never contains credentials or
// source addresses.
type AuthAudit struct {
	Event     string
	Outcome   string
	UserID    string
	RequestID string
	Detail    string
	CreatedAt time.Time
}

// CreateAuthChallenge stores a fresh single-use challenge.
func (s *Store) CreateAuthChallenge(ctx context.Context, challenge AuthChallenge) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO auth_challenges (challenge, public_key, nest_id, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?)
	`,
		challenge.Challenge,
		challenge.PublicKey,
		challenge.NestID,
		protocol.FormatTimestamp(challenge.CreatedAt),
		protocol.FormatTimestamp(challenge.ExpiresAt),
	)
	if err != nil {
		return fmt.Errorf("create auth challenge: %w", err)
	}
	return nil
}

// PruneAuthChallenges deletes challenges that expired before the cutoff.
func (s *Store) PruneAuthChallenges(ctx context.Context, before time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM auth_challenges WHERE expires_at < ?`,
		protocol.FormatTimestamp(before),
	); err != nil {
		return fmt.Errorf("prune auth challenges: %w", err)
	}
	return nil
}

// ConsumeAuthChallenge atomically marks a valid challenge used. It returns
// false for an unknown, expired, already-consumed, or mismatched challenge.
func (s *Store) ConsumeAuthChallenge(ctx context.Context, challenge, publicKey, nestID string, now time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE auth_challenges
		SET consumed_at = ?
		WHERE challenge = ? AND public_key = ? AND nest_id = ?
		  AND consumed_at IS NULL AND expires_at > ?
	`,
		protocol.FormatTimestamp(now),
		challenge,
		publicKey,
		nestID,
		protocol.FormatTimestamp(now),
	)
	if err != nil {
		return false, fmt.Errorf("consume auth challenge: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("challenge rows affected: %w", err)
	}
	return affected == 1, nil
}

// RegisterUser atomically consumes the challenge and inserts the account.
func (s *Store) RegisterUser(ctx context.Context, input NewUser) (User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin registration: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx, `
		UPDATE auth_challenges
		SET consumed_at = ?
		WHERE challenge = ? AND public_key = ? AND nest_id = ?
		  AND consumed_at IS NULL AND expires_at > ?
	`,
		protocol.FormatTimestamp(input.Now),
		input.Challenge,
		input.PublicKey,
		input.NestID,
		protocol.FormatTimestamp(input.Now),
	)
	if err != nil {
		return User{}, fmt.Errorf("consume registration challenge: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return User{}, fmt.Errorf("registration challenge rows affected: %w", err)
	}
	if affected != 1 {
		return User{}, ErrChallengeExpired
	}

	// Consume the invite before revealing whether the key or username is
	// already present. Any later failure rolls this back with the transaction.
	if len(input.InviteHash) > 0 {
		result, err := tx.ExecContext(ctx, `
			UPDATE invites
			SET uses = uses + 1
			WHERE code_hash = ? AND revoked_at IS NULL
			  AND (expires_at IS NULL OR expires_at > ?)
			  AND (max_uses = 0 OR uses < max_uses)
		`, input.InviteHash, protocol.FormatTimestamp(input.Now))
		if err != nil {
			return User{}, fmt.Errorf("consume invite: %w", err)
		}
		used, err := result.RowsAffected()
		if err != nil {
			return User{}, fmt.Errorf("invite rows affected: %w", err)
		}
		if used != 1 {
			return User{}, ErrInvalidInvite
		}
	}

	var bannedUntil sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT banned_until FROM users WHERE public_key = ?`,
		input.PublicKey,
	).Scan(&bannedUntil)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// New key; continue.
	case err != nil:
		return User{}, fmt.Errorf("check public key: %w", err)
	default:
		if bannedUntil.Valid {
			banned, parseErr := protocol.ParseTimestamp(bannedUntil.String)
			if parseErr != nil {
				return User{}, fmt.Errorf("parse banned_until: %w", parseErr)
			}
			if banned.After(input.Now) {
				return User{}, ErrBanned
			}
		}
		return User{}, ErrPublicKeyRegistered
	}

	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE username = ?)`,
		input.Username,
	).Scan(&exists); err != nil {
		return User{}, fmt.Errorf("check username: %w", err)
	}
	if exists {
		return User{}, ErrUsernameTaken
	}

	var userCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return User{}, fmt.Errorf("count users for owner: %w", err)
	}
	isOwner := userCount == 0

	now := protocol.FormatTimestamp(input.Now)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO users (id, public_key, username, display_name, avatar_url, created_at, updated_at, is_owner)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`,
		input.ID,
		input.PublicKey,
		input.Username,
		input.DisplayName,
		nullableString(input.AvatarURL),
		now,
		now,
		isOwner,
	)
	if err != nil {
		return User{}, fmt.Errorf("insert user: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit registration: %w", err)
	}

	return User{
		ID:          input.ID,
		PublicKey:   input.PublicKey,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		AvatarURL:   input.AvatarURL,
		CreatedAt:   input.Now.UTC(),
		UpdatedAt:   input.Now.UTC(),
		IsOwner:     isOwner,
	}, nil
}

// UserByPublicKey returns the account for a raw base64url public key.
func (s *Store) UserByPublicKey(ctx context.Context, publicKey string) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.public_key = ?`,
		publicKey,
	)
	return scanUser(row)
}

// UserByID returns the account for a user ID.
func (s *Store) UserByID(ctx context.Context, userID string) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.id = ?`,
		userID,
	)
	return scanUser(row)
}

// CreateAuthSession inserts a token family and its first refresh token.
func (s *Store) CreateAuthSession(ctx context.Context, family TokenFamily, token RefreshToken) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin auth session: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	created := protocol.FormatTimestamp(family.CreatedAt)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO auth_token_families (id, user_id, created_at, last_used_at)
		VALUES (?, ?, ?, ?)
	`, family.ID, family.UserID, created, created); err != nil {
		return fmt.Errorf("insert token family: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO refresh_tokens (id, family_id, user_id, token_hash, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`,
		token.ID,
		token.FamilyID,
		token.UserID,
		token.TokenHash,
		protocol.FormatTimestamp(token.CreatedAt),
		protocol.FormatTimestamp(token.ExpiresAt),
	); err != nil {
		return fmt.Errorf("insert refresh token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit auth session: %w", err)
	}
	return nil
}

// RotateRefreshToken consumes a refresh token and inserts its replacement in
// one transaction. Reusing a rotated token revokes the whole family.
func (s *Store) RotateRefreshToken(ctx context.Context, input RotateRefreshTokenParams) (RefreshRotation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("begin token rotation: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var (
		oldID         string
		familyID      string
		userID        string
		expiresAt     string
		revokedAt     sql.NullString
		familyRevoked sql.NullString
		avatarURL     sql.NullString
		bannedUntil   sql.NullString
		createdAt     string
		updatedAt     string
		isOwner       int
		user          User
	)
	err = tx.QueryRowContext(ctx, `
		SELECT rt.id, rt.family_id, rt.user_id, rt.expires_at, rt.revoked_at,
		       f.revoked_at,
		       u.id, u.public_key, u.username, u.display_name, u.avatar_url,
		       u.created_at, u.updated_at, u.banned_until, u.is_owner
		FROM refresh_tokens rt
		JOIN auth_token_families f ON f.id = rt.family_id
		JOIN users u ON u.id = rt.user_id
		WHERE rt.token_hash = ?
	`, input.OldHash).Scan(
		&oldID, &familyID, &userID, &expiresAt, &revokedAt,
		&familyRevoked,
		&user.ID, &user.PublicKey, &user.Username, &user.DisplayName, &avatarURL,
		&createdAt, &updatedAt, &bannedUntil, &isOwner,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return RefreshRotation{}, ErrTokenRevoked
	}
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("load refresh token: %w", err)
	}

	if familyRevoked.Valid {
		return RefreshRotation{}, ErrTokenRevoked
	}
	if revokedAt.Valid {
		if err := revokeFamilyTx(ctx, tx, familyID, input.Now, "refresh_reuse"); err != nil {
			return RefreshRotation{}, err
		}
		if err := tx.Commit(); err != nil {
			return RefreshRotation{}, fmt.Errorf("commit reuse revocation: %w", err)
		}
		return RefreshRotation{}, ErrTokenRevoked
	}

	expiry, err := protocol.ParseTimestamp(expiresAt)
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("parse refresh expiry: %w", err)
	}
	if !expiry.After(input.Now) {
		return RefreshRotation{}, ErrTokenExpired
	}

	user.AvatarURL = nullableStringValue(avatarURL)
	user.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("parse user created_at: %w", err)
	}
	user.UpdatedAt, err = protocol.ParseTimestamp(updatedAt)
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	if bannedUntil.Valid {
		banned, err := protocol.ParseTimestamp(bannedUntil.String)
		if err != nil {
			return RefreshRotation{}, fmt.Errorf("parse banned_until: %w", err)
		}
		user.BannedUntil = &banned
	}
	user.IsOwner = isOwner == 1
	if user.Banned(input.Now) {
		return RefreshRotation{}, ErrBanned
	}

	now := protocol.FormatTimestamp(input.Now)
	result, err := tx.ExecContext(ctx, `
		UPDATE refresh_tokens
		SET revoked_at = ?, revoked_reason = 'rotated'
		WHERE id = ? AND revoked_at IS NULL
	`, now, oldID)
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("revoke rotated token: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return RefreshRotation{}, fmt.Errorf("rotated rows affected: %w", err)
	}
	if affected != 1 {
		if err := revokeFamilyTx(ctx, tx, familyID, input.Now, "refresh_reuse"); err != nil {
			return RefreshRotation{}, err
		}
		if err := tx.Commit(); err != nil {
			return RefreshRotation{}, fmt.Errorf("commit race revocation: %w", err)
		}
		return RefreshRotation{}, ErrTokenRevoked
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO refresh_tokens (id, family_id, user_id, token_hash, created_at, expires_at, rotated_from)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		input.NewID,
		familyID,
		userID,
		input.NewHash,
		now,
		protocol.FormatTimestamp(input.NewExpiresAt),
		oldID,
	); err != nil {
		return RefreshRotation{}, fmt.Errorf("insert rotated token: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE auth_token_families SET last_used_at = ? WHERE id = ?
	`, now, familyID); err != nil {
		return RefreshRotation{}, fmt.Errorf("touch token family: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return RefreshRotation{}, fmt.Errorf("commit token rotation: %w", err)
	}
	return RefreshRotation{User: user, FamilyID: familyID}, nil
}

// RevokeRefreshToken revokes the presented refresh token. Unknown tokens are
// ignored so logout stays idempotent.
func (s *Store) RevokeRefreshToken(ctx context.Context, tokenHash []byte, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `
		UPDATE refresh_tokens
		SET revoked_at = ?, revoked_reason = 'logout'
		WHERE token_hash = ? AND revoked_at IS NULL
	`, protocol.FormatTimestamp(now), tokenHash); err != nil {
		return fmt.Errorf("revoke refresh token: %w", err)
	}
	return nil
}

// AuthPrincipal validates that the user and token family still exist, the
// family is not revoked, and the account is not banned at now.
func (s *Store) AuthPrincipal(ctx context.Context, userID, familyID string, now time.Time) (User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+userColumns+`, f.revoked_at
		FROM users u
		JOIN auth_token_families f ON f.user_id = u.id
		WHERE u.id = ? AND f.id = ?
	`, userID, familyID)
	user, err := scanUserWithFamily(row)
	if err != nil {
		return User{}, err
	}
	if user.Banned(now) {
		return User{}, ErrBanned
	}
	return user, nil
}

// UpdateUserProfileInput is a partial self-update of the authenticated user.
type UpdateUserProfileInput struct {
	DisplayName *string
	AvatarSet   bool
	AvatarURL   *string
	Now         time.Time
}

// UpdateUserProfile updates the display name and/or avatar of one user.
func (s *Store) UpdateUserProfile(ctx context.Context, userID string, input UpdateUserProfileInput) (User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin profile transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	user, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = ?`, userID))
	if err != nil {
		return User{}, err
	}
	if input.DisplayName != nil {
		user.DisplayName = *input.DisplayName
	}
	if input.AvatarSet {
		user.AvatarURL = input.AvatarURL
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	user.UpdatedAt = now
	var avatar any
	if user.AvatarURL != nil {
		avatar = *user.AvatarURL
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET display_name = ?, avatar_url = ?, updated_at = ? WHERE id = ?`,
		user.DisplayName, avatar, protocol.FormatTimestamp(now), userID,
	); err != nil {
		return User{}, fmt.Errorf("update profile: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit profile: %w", err)
	}
	return user, nil
}

// SetUserBannedUntil sets or clears an account ban. Moderation endpoints and
// policies land in N07; this is the store primitive they use.
func (s *Store) SetUserBannedUntil(ctx context.Context, userID string, until *time.Time, now time.Time) error {
	var value any
	if until != nil {
		value = protocol.FormatTimestamp(*until)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE users SET banned_until = ?, updated_at = ? WHERE id = ?`,
		value, protocol.FormatTimestamp(now), userID,
	)
	if err != nil {
		return fmt.Errorf("set user ban: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("ban rows affected: %w", err)
	}
	if affected != 1 {
		return ErrNotFound
	}
	return nil
}

// InsertAuthAudit records an authentication event without credentials.
func (s *Store) InsertAuthAudit(ctx context.Context, entry AuthAudit) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO auth_audit (event, outcome, user_id, request_id, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`,
		entry.Event,
		entry.Outcome,
		nullIfEmpty(entry.UserID),
		nullIfEmpty(entry.RequestID),
		nullIfEmpty(entry.Detail),
		protocol.FormatTimestamp(entry.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("insert auth audit: %w", err)
	}
	return nil
}

func revokeFamilyTx(ctx context.Context, tx *sql.Tx, familyID string, now time.Time, reason string) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE auth_token_families
		SET revoked_at = ?, revoked_reason = ?
		WHERE id = ? AND revoked_at IS NULL
	`, protocol.FormatTimestamp(now), reason, familyID); err != nil {
		return fmt.Errorf("revoke token family: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (User, error) {
	var (
		user        User
		avatarURL   sql.NullString
		bannedUntil sql.NullString
		createdAt   string
		updatedAt   string
		isOwner     int
	)
	err := row.Scan(
		&user.ID,
		&user.PublicKey,
		&user.Username,
		&user.DisplayName,
		&avatarURL,
		&createdAt,
		&updatedAt,
		&bannedUntil,
		&isOwner,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("scan user: %w", err)
	}
	user.AvatarURL = nullableStringValue(avatarURL)
	user.IsOwner = isOwner == 1
	user.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return User{}, fmt.Errorf("parse user created_at: %w", err)
	}
	user.UpdatedAt, err = protocol.ParseTimestamp(updatedAt)
	if err != nil {
		return User{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	if bannedUntil.Valid {
		banned, err := protocol.ParseTimestamp(bannedUntil.String)
		if err != nil {
			return User{}, fmt.Errorf("parse banned_until: %w", err)
		}
		user.BannedUntil = &banned
	}
	return user, nil
}

func scanUserWithFamily(row rowScanner) (User, error) {
	var (
		user          User
		avatarURL     sql.NullString
		bannedUntil   sql.NullString
		createdAt     string
		updatedAt     string
		isOwner       int
		familyRevoked sql.NullString
	)
	err := row.Scan(
		&user.ID,
		&user.PublicKey,
		&user.Username,
		&user.DisplayName,
		&avatarURL,
		&createdAt,
		&updatedAt,
		&bannedUntil,
		&isOwner,
		&familyRevoked,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrTokenRevoked
	}
	if err != nil {
		return User{}, fmt.Errorf("scan principal: %w", err)
	}
	if familyRevoked.Valid {
		return User{}, ErrTokenRevoked
	}
	user.AvatarURL = nullableStringValue(avatarURL)
	user.IsOwner = isOwner == 1
	user.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return User{}, fmt.Errorf("parse user created_at: %w", err)
	}
	user.UpdatedAt, err = protocol.ParseTimestamp(updatedAt)
	if err != nil {
		return User{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	if bannedUntil.Valid {
		banned, err := protocol.ParseTimestamp(bannedUntil.String)
		if err != nil {
			return User{}, fmt.Errorf("parse banned_until: %w", err)
		}
		user.BannedUntil = &banned
	}
	return user, nil
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableStringValue(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	out := value.String
	return &out
}
