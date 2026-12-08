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

// Package auth implements the nest's Ed25519 challenge-response identity flow,
// access and refresh tokens, and REST bearer authentication.
package auth

import (
	"errors"
	"fmt"
)

// Error is a protocol-shaped authentication failure. Codes and statuses come
// from the pinned huginn-protocol error catalog.
type Error struct {
	Code       string
	Status     int
	Message    string
	Details    any
	RetryAfter int
	Cause      error
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("auth %s: %v", e.Code, e.Cause)
	}
	return "auth " + e.Code
}

func (e *Error) Unwrap() error { return e.Cause }

// Is matches errors by protocol code, so wrapped copies still compare to the
// sentinel values below.
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && other.Code == e.Code
}

func newError(code string, status int, message string) *Error {
	return &Error{Code: code, Status: status, Message: message}
}

func withCause(base *Error, cause error) *Error {
	return &Error{
		Code:    base.Code,
		Status:  base.Status,
		Message: base.Message,
		Details: base.Details,
		Cause:   cause,
	}
}

// Authentication errors. Status and code pairs are normative.
var (
	ErrInvalidRequest     = newError("invalid_request", 400, "The request body is invalid.")
	ErrInvalidSignature   = newError("invalid_signature", 401, "The signature does not verify.")
	ErrChallengeExpired   = newError("challenge_expired", 401, "The challenge expired or was already used.")
	ErrTokenExpired       = newError("token_expired", 401, "The token expired.")
	ErrTokenRevoked       = newError("token_revoked", 401, "The token was revoked.")
	ErrUnauthorized       = newError("unauthorized", 401, "Authentication is required.")
	ErrForbidden          = newError("forbidden", 403, "You are not allowed to do that.")
	ErrRegistrationClosed = newError("registration_closed", 403, "Registration is closed on this nest.")
	ErrInvalidInvite      = newError("invalid_invite", 403, "The invite is invalid.")
	ErrNotRegistered      = newError("not_registered", 404, "This public key has no account on this nest.")
	ErrAlreadyRegistered  = newError("already_registered", 409, "This public key already has an account.")
	ErrUsernameTaken      = newError("username_taken", 409, "That username is already in use.")
	ErrRateLimited        = newError("rate_limited", 429, "Too many authentication attempts.")
	ErrInternal           = newError("internal", 500, "Internal server error.")
)

// IsCode reports whether err carries the given protocol code.
func IsCode(err error, code string) bool {
	var target *Error
	return errors.As(err, &target) && target.Code == code
}
