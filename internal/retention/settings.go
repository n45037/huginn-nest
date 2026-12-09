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

// Package retention owns the global message cap, its runtime settings, and the
// asynchronous eviction worker.
package retention

import (
	"fmt"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

// Settings bounds from the pinned protocol schema.
const (
	MinMaxMessages     = 100
	MaxMaxMessages     = 1000000000
	MinBatchSize       = 1
	MaxBatchSize       = 10000
	MinCheckIntervalMS = 1000
	MaxCheckIntervalMS = 3600000
)

// Settings is the wire-facing retention configuration.
type Settings struct {
	Enabled         bool
	MaxMessages     int
	BatchSize       int
	CheckIntervalMS int
}

// DefaultSettings returns the protocol defaults: disabled, 100k messages,
// 1000 per batch, 30s between passes.
func DefaultSettings() Settings {
	return Settings{
		Enabled:         false,
		MaxMessages:     store.DefaultRetentionMaxMessages,
		BatchSize:       store.DefaultRetentionBatchSize,
		CheckIntervalMS: store.DefaultRetentionCheckIntervalMS,
	}
}

// Interval is the minimum delay between worker passes.
func (s Settings) Interval() time.Duration {
	return time.Duration(s.CheckIntervalMS) * time.Millisecond
}

// Update is a partial PATCH body. Nil fields are left unchanged.
type Update struct {
	Enabled         *bool
	MaxMessages     *int
	BatchSize       *int
	CheckIntervalMS *int
}

// FieldError is a validation failure that maps to 400 invalid_request with a
// field and a human-readable reason.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("retention: invalid %s: %s", e.Field, e.Reason)
}

// Apply merges a partial update over current settings and validates the
// result. It never returns a partially applied configuration.
func (u Update) Apply(current Settings) (Settings, error) {
	next := current
	changed := false
	if u.Enabled != nil {
		next.Enabled = *u.Enabled
		changed = true
	}
	if u.MaxMessages != nil {
		next.MaxMessages = *u.MaxMessages
		changed = true
	}
	if u.BatchSize != nil {
		next.BatchSize = *u.BatchSize
		changed = true
	}
	if u.CheckIntervalMS != nil {
		next.CheckIntervalMS = *u.CheckIntervalMS
		changed = true
	}
	if !changed {
		return Settings{}, &FieldError{Field: "request", Reason: "at least one field is required"}
	}
	if err := next.Validate(); err != nil {
		return Settings{}, err
	}
	return next, nil
}

// Validate checks every field and the batch_size <= max_messages invariant.
func (s Settings) Validate() error {
	if s.MaxMessages < MinMaxMessages || s.MaxMessages > MaxMaxMessages {
		return &FieldError{
			Field:  "max_messages",
			Reason: fmt.Sprintf("must be between %d and %d", MinMaxMessages, MaxMaxMessages),
		}
	}
	if s.BatchSize < MinBatchSize || s.BatchSize > MaxBatchSize {
		return &FieldError{
			Field:  "batch_size",
			Reason: fmt.Sprintf("must be between %d and %d", MinBatchSize, MaxBatchSize),
		}
	}
	if s.CheckIntervalMS < MinCheckIntervalMS || s.CheckIntervalMS > MaxCheckIntervalMS {
		return &FieldError{
			Field:  "check_interval_ms",
			Reason: fmt.Sprintf("must be between %d and %d", MinCheckIntervalMS, MaxCheckIntervalMS),
		}
	}
	if s.BatchSize > s.MaxMessages {
		return &FieldError{Field: "batch_size", Reason: "must not exceed max_messages"}
	}
	return nil
}

// Status is the settings plus current counters.
type Status struct {
	Settings         Settings
	MessageCount     int64
	LastEvictedAt    *time.Time
	LastReconciledAt *time.Time
}

func settingsFromStore(raw store.RetentionSettings) Settings {
	return Settings{
		Enabled:         raw.Enabled,
		MaxMessages:     raw.MaxMessages,
		BatchSize:       raw.BatchSize,
		CheckIntervalMS: raw.CheckIntervalMS,
	}
}

func (s Settings) toStore() store.RetentionSettings {
	return store.RetentionSettings{
		Enabled:         s.Enabled,
		MaxMessages:     s.MaxMessages,
		BatchSize:       s.BatchSize,
		CheckIntervalMS: s.CheckIntervalMS,
	}
}

func statusFromStore(raw store.RetentionStatus) Status {
	return Status{
		Settings:         settingsFromStore(raw.Settings),
		MessageCount:     raw.MessageCount,
		LastEvictedAt:    raw.LastEvictedAt,
		LastReconciledAt: raw.LastReconciledAt,
	}
}
