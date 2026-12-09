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
	"strconv"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

// Retention settings keys in nest_settings.
const (
	settingRetentionEnabled         = "retention.enabled"
	settingRetentionMaxMessages     = "retention.max_messages"
	settingRetentionBatchSize       = "retention.batch_size"
	settingRetentionCheckIntervalMS = "retention.check_interval_ms"
)

const (
	// DefaultRetentionMaxMessages is the protocol default cap.
	DefaultRetentionMaxMessages = 100000
	// DefaultRetentionBatchSize is the protocol default eviction batch.
	DefaultRetentionBatchSize = 1000
	// DefaultRetentionCheckIntervalMS is the protocol default pass interval.
	DefaultRetentionCheckIntervalMS = 30000
)

// RetentionSettings is the global message retention configuration.
type RetentionSettings struct {
	Enabled         bool
	MaxMessages     int
	BatchSize       int
	CheckIntervalMS int
}

// DefaultRetentionSettings returns the documented disabled defaults.
func DefaultRetentionSettings() RetentionSettings {
	return RetentionSettings{
		Enabled:         false,
		MaxMessages:     DefaultRetentionMaxMessages,
		BatchSize:       DefaultRetentionBatchSize,
		CheckIntervalMS: DefaultRetentionCheckIntervalMS,
	}
}

// RetentionStatus is the settings plus the stored counters.
type RetentionStatus struct {
	Settings         RetentionSettings
	MessageCount     int64
	LastEvictedAt    *time.Time
	LastReconciledAt *time.Time
}

// MessagePruneGroup is the retention outcome for one affected channel.
type MessagePruneGroup struct {
	ChannelID       string
	BeforeMessageID *string
	DeletedCount    int
}

// MessagePruneResult is one eviction batch.
type MessagePruneResult struct {
	Deleted int
	Groups  []MessagePruneGroup
}

// RetentionSettings reads the stored retention configuration, falling back to
// the protocol defaults for missing keys.
func (s *Store) RetentionSettings(ctx context.Context) (RetentionSettings, error) {
	settings := DefaultRetentionSettings()
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, value FROM nest_settings WHERE key LIKE 'retention.%'
	`)
	if err != nil {
		return RetentionSettings{}, fmt.Errorf("load retention settings: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return RetentionSettings{}, fmt.Errorf("scan retention setting: %w", err)
		}
		switch key {
		case settingRetentionEnabled:
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return RetentionSettings{}, fmt.Errorf("parse %s: %w", key, err)
			}
			settings.Enabled = parsed
		case settingRetentionMaxMessages:
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return RetentionSettings{}, fmt.Errorf("parse %s: %w", key, err)
			}
			settings.MaxMessages = parsed
		case settingRetentionBatchSize:
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return RetentionSettings{}, fmt.Errorf("parse %s: %w", key, err)
			}
			settings.BatchSize = parsed
		case settingRetentionCheckIntervalMS:
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return RetentionSettings{}, fmt.Errorf("parse %s: %w", key, err)
			}
			settings.CheckIntervalMS = parsed
		}
	}
	if err := rows.Err(); err != nil {
		return RetentionSettings{}, fmt.Errorf("iterate retention settings: %w", err)
	}
	return settings, nil
}

// UpdateRetentionSettings persists all retention fields in one transaction so
// an invalid or failed update cannot partially apply.
func (s *Store) UpdateRetentionSettings(ctx context.Context, settings RetentionSettings, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retention settings: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	values := []struct {
		key   string
		value string
	}{
		{settingRetentionEnabled, strconv.FormatBool(settings.Enabled)},
		{settingRetentionMaxMessages, strconv.Itoa(settings.MaxMessages)},
		{settingRetentionBatchSize, strconv.Itoa(settings.BatchSize)},
		{settingRetentionCheckIntervalMS, strconv.Itoa(settings.CheckIntervalMS)},
	}
	updatedAt := protocol.FormatTimestamp(now)
	for _, value := range values {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO nest_settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET
				value = excluded.value,
				updated_at = excluded.updated_at
		`, value.key, value.value, updatedAt); err != nil {
			return fmt.Errorf("write retention setting %s: %w", value.key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retention settings: %w", err)
	}
	return nil
}

// RetentionStatus returns the stored settings and counters.
func (s *Store) RetentionStatus(ctx context.Context) (RetentionStatus, error) {
	settings, err := s.RetentionSettings(ctx)
	if err != nil {
		return RetentionStatus{}, err
	}
	var (
		status        RetentionStatus
		lastEvicted   sql.NullString
		lastReconcile sql.NullString
	)
	if err := s.db.QueryRowContext(ctx, `
		SELECT message_count, last_eviction_at, last_reconcile_at
		FROM nest_stats WHERE id = 1
	`).Scan(&status.MessageCount, &lastEvicted, &lastReconcile); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return RetentionStatus{}, errors.New("store: nest_stats row is missing")
		}
		return RetentionStatus{}, fmt.Errorf("load retention status: %w", err)
	}
	status.Settings = settings
	if lastEvicted.Valid {
		value, err := protocol.ParseTimestamp(lastEvicted.String)
		if err != nil {
			return RetentionStatus{}, fmt.Errorf("parse last_eviction_at: %w", err)
		}
		status.LastEvictedAt = &value
	}
	if lastReconcile.Valid {
		value, err := protocol.ParseTimestamp(lastReconcile.String)
		if err != nil {
			return RetentionStatus{}, fmt.Errorf("parse last_reconcile_at: %w", err)
		}
		status.LastReconciledAt = &value
	}
	return status, nil
}

// ReconcileMessageCount repairs the stored count from COUNT(*) and records the
// reconciliation time.
func (s *Store) ReconcileMessageCount(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin reconcile message count: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	nowText := protocol.FormatTimestamp(now)
	if _, err := tx.ExecContext(ctx, `
		UPDATE nest_stats
		SET message_count = (SELECT COUNT(*) FROM messages),
		    last_reconcile_at = ?,
		    updated_at = ?
		WHERE id = 1
	`, nowText, nowText); err != nil {
		return 0, fmt.Errorf("reconcile message count: %w", err)
	}
	var count int64
	if err := tx.QueryRowContext(ctx, `SELECT message_count FROM nest_stats WHERE id = 1`).Scan(&count); err != nil {
		return 0, fmt.Errorf("read reconciled message count: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit reconcile message count: %w", err)
	}
	return count, nil
}

// MessageCount returns the stored message count.
func (s *Store) MessageCount(ctx context.Context) (int64, error) {
	var count int64
	if err := s.db.QueryRowContext(ctx, `SELECT message_count FROM nest_stats WHERE id = 1`).Scan(&count); err != nil {
		return 0, fmt.Errorf("load message count: %w", err)
	}
	return count, nil
}

// OldestMessageAt returns the created_at of the oldest message, if any.
func (s *Store) OldestMessageAt(ctx context.Context) (time.Time, bool, error) {
	var raw sql.NullString
	if err := s.db.QueryRowContext(ctx, `
		SELECT created_at FROM messages ORDER BY created_at ASC, id ASC LIMIT 1
	`).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, fmt.Errorf("load oldest message: %w", err)
	}
	if !raw.Valid {
		return time.Time{}, false, nil
	}
	value, err := protocol.ParseTimestamp(raw.String)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("parse oldest message created_at: %w", err)
	}
	return value, true, nil
}

// PruneOldestMessages deletes the oldest limit messages, queues their attachment
// storage keys, updates last_eviction_at, and reports the per-channel boundary
// left after the batch. Everything happens in one transaction.
func (s *Store) PruneOldestMessages(ctx context.Context, limit int, now time.Time) (MessagePruneResult, error) {
	if limit < 1 || limit > 10000 {
		return MessagePruneResult{}, errors.New("store: prune limit must be between 1 and 10000")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MessagePruneResult{}, fmt.Errorf("begin prune messages: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, channel_id FROM messages
		ORDER BY created_at ASC, id ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return MessagePruneResult{}, fmt.Errorf("list oldest messages: %w", err)
	}
	ids := make([]string, 0, limit)
	channelOrder := make([]string, 0, 4)
	perChannel := make(map[string]int, 4)
	for rows.Next() {
		var messageID, channelID string
		if err := rows.Scan(&messageID, &channelID); err != nil {
			_ = rows.Close()
			return MessagePruneResult{}, fmt.Errorf("scan oldest message: %w", err)
		}
		ids = append(ids, messageID)
		if _, ok := perChannel[channelID]; !ok {
			channelOrder = append(channelOrder, channelID)
		}
		perChannel[channelID]++
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return MessagePruneResult{}, fmt.Errorf("iterate oldest messages: %w", err)
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return MessagePruneResult{}, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, messageID := range ids {
		args = append(args, messageID)
	}

	//nolint:gosec // placeholders are generated from a slice length; values stay parameterized.
	attachmentRows, err := tx.QueryContext(ctx, `
		SELECT storage_key FROM attachments WHERE message_id IN (`+placeholders+`)
	`, args...)
	if err != nil {
		return MessagePruneResult{}, fmt.Errorf("list evicted attachments: %w", err)
	}
	keys := make([]string, 0, 8)
	for attachmentRows.Next() {
		var key string
		if err := attachmentRows.Scan(&key); err != nil {
			_ = attachmentRows.Close()
			return MessagePruneResult{}, fmt.Errorf("scan evicted attachment: %w", err)
		}
		keys = append(keys, key)
	}
	if err := attachmentRows.Err(); err != nil {
		_ = attachmentRows.Close()
		return MessagePruneResult{}, fmt.Errorf("iterate evicted attachments: %w", err)
	}
	_ = attachmentRows.Close()

	nowText := protocol.FormatTimestamp(now)
	for _, key := range keys {
		if err := enqueueFileDeletionTx(ctx, tx, key, now); err != nil {
			return MessagePruneResult{}, err
		}
	}

	//nolint:gosec // placeholders are generated from a slice length; values stay parameterized.
	result, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return MessagePruneResult{}, fmt.Errorf("prune messages: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return MessagePruneResult{}, fmt.Errorf("pruned rows affected: %w", err)
	}
	if int(deleted) != len(ids) {
		return MessagePruneResult{}, fmt.Errorf("pruned %d messages, expected %d", deleted, len(ids))
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE nest_stats
		SET last_eviction_at = ?, updated_at = ?
		WHERE id = 1
	`, nowText, nowText); err != nil {
		return MessagePruneResult{}, fmt.Errorf("record eviction: %w", err)
	}

	groups := make([]MessagePruneGroup, 0, len(channelOrder))
	for _, channelID := range channelOrder {
		group := MessagePruneGroup{
			ChannelID:    channelID,
			DeletedCount: perChannel[channelID],
		}
		var boundary string
		err := tx.QueryRowContext(ctx, `
			SELECT id FROM messages WHERE channel_id = ?
			ORDER BY created_at ASC, id ASC LIMIT 1
		`, channelID).Scan(&boundary)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			group.BeforeMessageID = nil
		case err != nil:
			return MessagePruneResult{}, fmt.Errorf("load channel boundary: %w", err)
		default:
			group.BeforeMessageID = &boundary
		}
		groups = append(groups, group)
	}

	if err := tx.Commit(); err != nil {
		return MessagePruneResult{}, fmt.Errorf("commit prune messages: %w", err)
	}
	return MessagePruneResult{Deleted: int(deleted), Groups: groups}, nil
}

// ReclaimDisk frees deleted pages and truncates the WAL. It is called by the
// retention worker, never from a request path.
func (s *Store) ReclaimDisk(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `PRAGMA incremental_vacuum`); err != nil {
		return fmt.Errorf("incremental vacuum: %w", err)
	}
	var busy, logFrames, checkpointed int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).
		Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("wal checkpoint: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("wal checkpoint busy: %d log frames, %d checkpointed", logFrames, checkpointed)
	}
	return nil
}
