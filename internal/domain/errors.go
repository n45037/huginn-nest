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

package domain

import (
	"fmt"
	"net/http"
)

// Error is a protocol-shaped domain failure.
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
		return fmt.Sprintf("domain %s: %v", e.Code, e.Cause)
	}
	return "domain " + e.Code
}

func (e *Error) Unwrap() error { return e.Cause }

func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && other.Code == e.Code
}

var (
	// ErrNotFound hides both missing and invisible resources.
	ErrNotFound = &Error{Code: "not_found", Status: http.StatusNotFound, Message: "Resource not found."}
	// ErrForbidden is an authenticated permission failure.
	ErrForbidden = &Error{Code: "forbidden", Status: http.StatusForbidden, Message: "You are not allowed to do that."}
	// ErrConflict is a state conflict.
	ErrConflict = &Error{Code: "conflict", Status: http.StatusConflict, Message: "The request conflicts with the current state."}
	// ErrInternal is an unexpected server failure.
	ErrInternal = &Error{Code: "internal", Status: http.StatusInternalServerError, Message: "Internal server error."}
	// ErrInvalidCursor is an unknown, expired, or mismatched cursor.
	ErrInvalidCursor = &Error{Code: "invalid_cursor", Status: http.StatusBadRequest, Message: "The cursor is invalid for this request."}
)

// RateLimited builds a 429 with a retry hint.
func RateLimited(retryAfter int) *Error {
	if retryAfter < 1 {
		retryAfter = 1
	}
	return &Error{
		Code:       "rate_limited",
		Status:     http.StatusTooManyRequests,
		Message:    "Too many requests.",
		Details:    map[string]any{"retry_after": retryAfter},
		RetryAfter: retryAfter,
	}
}

// NonceConflict builds a 409 for an idempotency nonce reused with new content.
func NonceConflict(messageID string) *Error {
	return &Error{
		Code:    "nonce_conflict",
		Status:  http.StatusConflict,
		Message: "The nonce was already used with different content.",
		Details: map[string]any{"message_id": messageID},
	}
}

// InvalidField builds a 400 invalid_request error with the protocol detail
// shape.
func InvalidField(field, reason string) *Error {
	return &Error{
		Code:    "invalid_request",
		Status:  http.StatusBadRequest,
		Message: "The request body is invalid.",
		Details: map[string]any{"field": field, "reason": reason},
	}
}

// Conflict builds a 409 conflict error with resource and ID details.
func Conflict(resource, id string) *Error {
	return &Error{
		Code:    "conflict",
		Status:  http.StatusConflict,
		Message: "The request conflicts with the current state.",
		Details: map[string]any{"resource": resource, "id": id},
	}
}

// Internal wraps an unexpected error without exposing it to clients.
func Internal(cause error) *Error {
	return &Error{
		Code:    "internal",
		Status:  http.StatusInternalServerError,
		Message: "Internal server error.",
		Cause:   cause,
	}
}
