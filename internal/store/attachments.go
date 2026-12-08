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
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/protocol"
)

const attachmentColumns = `id, message_id, channel_id, uploader_id, filename,
	content_type, size_bytes, storage_key, width, height, created_at`

// Attachment is one uploaded file's metadata. StorageKey is never exposed over
// the wire.
type Attachment struct {
	ID          string
	MessageID   *string
	ChannelID   string
	UploaderID  string
	Filename    string
	ContentType string
	SizeBytes   int64
	StorageKey  string
	Width       *int
	Height      *int
	CreatedAt   time.Time
}

// ReactionSummary is the aggregate for one emoji on one message. Me is relative
// to the viewer requested by the caller.
type ReactionSummary struct {
	Emoji string
	Count int
	Me    bool
}

// FileDeletion is one queued attachment file removal.
type FileDeletion struct {
	ID         string
	StorageKey string
	Attempts   int
}

// CreateAttachment inserts metadata for an already stored file.
func (s *Store) CreateAttachment(ctx context.Context, attachment Attachment) (Attachment, error) {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO attachments (
			id, message_id, channel_id, uploader_id, filename, content_type,
			size_bytes, storage_key, width, height, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		attachment.ID,
		nullableString(attachment.MessageID),
		attachment.ChannelID,
		attachment.UploaderID,
		attachment.Filename,
		attachment.ContentType,
		attachment.SizeBytes,
		attachment.StorageKey,
		nullableInt(attachment.Width),
		nullableInt(attachment.Height),
		protocol.FormatTimestamp(attachment.CreatedAt),
	); err != nil {
		return Attachment{}, fmt.Errorf("create attachment: %w", err)
	}
	return attachment, nil
}

// AttachmentByID returns one attachment's metadata.
func (s *Store) AttachmentByID(ctx context.Context, attachmentID string) (Attachment, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+attachmentColumns+`
		FROM attachments
		WHERE id = ?
	`, attachmentID)
	return scanAttachment(row)
}

// AttachmentsByMessageIDs loads attachments for a set of messages, ordered by
// creation time.
func (s *Store) AttachmentsByMessageIDs(ctx context.Context, messageIDs []string) (map[string][]Attachment, error) {
	result := make(map[string][]Attachment, len(messageIDs))
	if len(messageIDs) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(messageIDs)), ",")
	args := make([]any, 0, len(messageIDs))
	for _, messageID := range messageIDs {
		args = append(args, messageID)
	}
	// #nosec G202 -- placeholders are generated from a slice length; values stay parameterized.
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+attachmentColumns+`
		FROM attachments
		WHERE message_id IN (`+placeholders+`)
		ORDER BY created_at ASC, id ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("load message attachments: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		attachment, err := scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		if attachment.MessageID != nil {
			result[*attachment.MessageID] = append(result[*attachment.MessageID], attachment)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate message attachments: %w", err)
	}
	return result, nil
}

// AddReaction inserts one reaction idempotently and returns the count after the
// operation and whether it changed.
func (s *Store) AddReaction(ctx context.Context, messageID, userID, emoji string, now time.Time) (int, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin add reaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO reactions (message_id, user_id, emoji, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(message_id, user_id, emoji) DO NOTHING
	`, messageID, userID, emoji, protocol.FormatTimestamp(now))
	if err != nil {
		return 0, false, fmt.Errorf("add reaction: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, false, fmt.Errorf("reaction rows affected: %w", err)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM reactions WHERE message_id = ? AND emoji = ?
	`, messageID, emoji).Scan(&count); err != nil {
		return 0, false, fmt.Errorf("count reactions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit add reaction: %w", err)
	}
	return count, affected == 1, nil
}

// RemoveReaction removes one reaction idempotently and returns the count after
// the operation and whether it changed.
func (s *Store) RemoveReaction(ctx context.Context, messageID, userID, emoji string) (int, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin remove reaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx, `
		DELETE FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?
	`, messageID, userID, emoji)
	if err != nil {
		return 0, false, fmt.Errorf("remove reaction: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, false, fmt.Errorf("reaction rows affected: %w", err)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM reactions WHERE message_id = ? AND emoji = ?
	`, messageID, emoji).Scan(&count); err != nil {
		return 0, false, fmt.Errorf("count reactions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit remove reaction: %w", err)
	}
	return count, affected == 1, nil
}

// ReactionSummaries aggregates reactions per message and emoji, with Me set for
// viewerID.
func (s *Store) ReactionSummaries(ctx context.Context, messageIDs []string, viewerID string) (map[string][]ReactionSummary, error) {
	result := make(map[string][]ReactionSummary, len(messageIDs))
	if len(messageIDs) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(messageIDs)), ",")
	args := make([]any, 0, len(messageIDs)+1)
	args = append(args, viewerID)
	for _, messageID := range messageIDs {
		args = append(args, messageID)
	}
	// #nosec G202 -- placeholders are generated from a slice length; values stay parameterized.
	rows, err := s.db.QueryContext(ctx, `
		SELECT message_id, emoji, COUNT(*),
		       MAX(CASE WHEN user_id = ? THEN 1 ELSE 0 END) AS me
		FROM reactions
		WHERE message_id IN (`+placeholders+`)
		GROUP BY message_id, emoji
		ORDER BY message_id, MIN(created_at), emoji
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("load reaction summaries: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var (
			messageID string
			summary   ReactionSummary
			me        int
		)
		if err := rows.Scan(&messageID, &summary.Emoji, &summary.Count, &me); err != nil {
			return nil, fmt.Errorf("scan reaction summary: %w", err)
		}
		summary.Me = me == 1
		result[messageID] = append(result[messageID], summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reaction summaries: %w", err)
	}
	return result, nil
}

// DueFileDeletions returns queued file removals whose retry time has passed.
func (s *Store) DueFileDeletions(ctx context.Context, now time.Time, limit int) ([]FileDeletion, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("store: file deletion limit must be between 1 and 100")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, storage_key, attempts
		FROM pending_file_deletions
		WHERE next_attempt_at <= ?
		ORDER BY next_attempt_at ASC, id ASC
		LIMIT ?
	`, protocol.FormatTimestamp(now), limit)
	if err != nil {
		return nil, fmt.Errorf("list file deletions: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	deletions := make([]FileDeletion, 0, limit)
	for rows.Next() {
		var deletion FileDeletion
		if err := rows.Scan(&deletion.ID, &deletion.StorageKey, &deletion.Attempts); err != nil {
			return nil, fmt.Errorf("scan file deletion: %w", err)
		}
		deletions = append(deletions, deletion)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate file deletions: %w", err)
	}
	return deletions, nil
}

// CompleteFileDeletion removes a finished deletion row.
func (s *Store) CompleteFileDeletion(ctx context.Context, deletionID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM pending_file_deletions WHERE id = ?`, deletionID); err != nil {
		return fmt.Errorf("complete file deletion: %w", err)
	}
	return nil
}

// RetryFileDeletion records a failed attempt and its next retry time.
func (s *Store) RetryFileDeletion(ctx context.Context, deletionID string, attempts int, next time.Time) error {
	if _, err := s.db.ExecContext(ctx, `
		UPDATE pending_file_deletions
		SET attempts = ?, next_attempt_at = ?
		WHERE id = ?
	`, attempts, protocol.FormatTimestamp(next), deletionID); err != nil {
		return fmt.Errorf("retry file deletion: %w", err)
	}
	return nil
}

// PruneUnattachedAttachments queues and removes uploads older than the cutoff.
func (s *Store) PruneUnattachedAttachments(ctx context.Context, olderThan time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin prune attachments: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	rows, err := tx.QueryContext(ctx, `
		SELECT storage_key
		FROM attachments
		WHERE message_id IS NULL AND created_at < ?
	`, protocol.FormatTimestamp(olderThan))
	if err != nil {
		return 0, fmt.Errorf("list unattached attachments: %w", err)
	}
	keys := make([]string, 0, 8)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan unattached attachment: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("iterate unattached attachments: %w", err)
	}
	_ = rows.Close()
	if len(keys) == 0 {
		return 0, nil
	}
	for _, key := range keys {
		if err := enqueueFileDeletionTx(ctx, tx, key, olderThan); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM attachments WHERE message_id IS NULL AND created_at < ?
	`, protocol.FormatTimestamp(olderThan)); err != nil {
		return 0, fmt.Errorf("delete unattached attachments: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit prune attachments: %w", err)
	}
	return len(keys), nil
}

func enqueueFileDeletionTx(ctx context.Context, tx *sql.Tx, storageKey string, now time.Time) error {
	deletionID, err := id.New("fdl")
	if err != nil {
		return fmt.Errorf("file deletion id: %w", err)
	}
	nowText := protocol.FormatTimestamp(now)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pending_file_deletions (
			id, storage_key, attempts, next_attempt_at, created_at
		) VALUES (?, ?, 0, ?, ?)
		ON CONFLICT(storage_key) DO NOTHING
	`, deletionID, storageKey, nowText, nowText); err != nil {
		return fmt.Errorf("queue file deletion: %w", err)
	}
	return nil
}

func scanAttachment(row rowScanner) (Attachment, error) {
	var (
		attachment Attachment
		messageID  sql.NullString
		width      sql.NullInt64
		height     sql.NullInt64
		createdAt  string
	)
	err := row.Scan(
		&attachment.ID,
		&messageID,
		&attachment.ChannelID,
		&attachment.UploaderID,
		&attachment.Filename,
		&attachment.ContentType,
		&attachment.SizeBytes,
		&attachment.StorageKey,
		&width,
		&height,
		&createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	if err != nil {
		return Attachment{}, fmt.Errorf("scan attachment: %w", err)
	}
	attachment.MessageID = nullableStringValue(messageID)
	attachment.Width = nullableIntValue(width)
	attachment.Height = nullableIntValue(height)
	attachment.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Attachment{}, fmt.Errorf("parse attachment created_at: %w", err)
	}
	return attachment, nil
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableIntValue(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	out := int(value.Int64)
	return &out
}
