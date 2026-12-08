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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
)

const messageColumns = `m.id, m.channel_id, m.author_id, m.content, m.embeds,
	m.reply_to, m.nonce, m.mention_everyone, m.created_at, m.edited_at`

var (
	// ErrNonceExists means another message already used this author/nonce pair.
	ErrNonceExists = errors.New("store: message nonce already exists")
	// ErrInvalidMessageCursor means a cursor message is missing or in another channel.
	ErrInvalidMessageCursor = errors.New("store: invalid message cursor")
	// ErrAttachmentUnavailable means an attachment is missing, already attached,
	// or not uploaded by this author in this channel.
	ErrAttachmentUnavailable = errors.New("store: attachment is not available for this message")
)

// MessageSelector selects a message page direction.
type MessageSelector int

const (
	// MessagesNewest returns the newest page.
	MessagesNewest MessageSelector = iota
	// MessagesBefore returns messages older than the cursor.
	MessagesBefore
	// MessagesAfter returns messages newer than the cursor.
	MessagesAfter
	// MessagesAround returns a window centered on the cursor.
	MessagesAround
)

// Message is one channel message plus its hydrated author and mentions.
type Message struct {
	ID              string
	ChannelID       string
	AuthorID        string
	Content         string
	Embeds          json.RawMessage
	ReplyTo         *string
	Nonce           string
	MentionEveryone bool
	CreatedAt       time.Time
	EditedAt        *time.Time
	Author          User
	Mentions        []User
	Attachments     []Attachment
	Reactions       []ReactionSummary
}

// MessagePage is one ordered page of messages.
type MessagePage struct {
	Items    []Message
	HasOlder bool
	HasNewer bool
}

// CreateMessage inserts a message, its mention rows, and any attachment links.
// It returns ErrNonceExists when the author/nonce pair is already present and
// ErrAttachmentUnavailable when an attachment cannot be claimed.
func (s *Store) CreateMessage(ctx context.Context, message Message, mentionIDs, attachmentIDs []string) (Message, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, fmt.Errorf("begin create message: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	embeds := message.Embeds
	if len(embeds) == 0 {
		embeds = json.RawMessage(`[]`)
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, channel_id, author_id, content, embeds, reply_to, nonce,
			mention_everyone, created_at, edited_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(author_id, nonce) DO NOTHING
	`,
		message.ID,
		message.ChannelID,
		message.AuthorID,
		message.Content,
		string(embeds),
		nullableString(message.ReplyTo),
		message.Nonce,
		message.MentionEveryone,
		protocol.FormatTimestamp(message.CreatedAt),
		nullableTime(message.EditedAt),
	)
	if err != nil {
		return Message{}, fmt.Errorf("insert message: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Message{}, fmt.Errorf("message rows affected: %w", err)
	}
	if affected == 0 {
		return Message{}, ErrNonceExists
	}

	for _, attachmentID := range attachmentIDs {
		result, err := tx.ExecContext(ctx, `
			UPDATE attachments
			SET message_id = ?
			WHERE id = ? AND message_id IS NULL AND uploader_id = ? AND channel_id = ?
		`, message.ID, attachmentID, message.AuthorID, message.ChannelID)
		if err != nil {
			return Message{}, fmt.Errorf("attach message file: %w", err)
		}
		attached, err := result.RowsAffected()
		if err != nil {
			return Message{}, fmt.Errorf("attachment rows affected: %w", err)
		}
		if attached != 1 {
			return Message{}, ErrAttachmentUnavailable
		}
	}

	for _, userID := range mentionIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO message_mentions (message_id, user_id) VALUES (?, ?)
			ON CONFLICT DO NOTHING
		`, message.ID, userID); err != nil {
			return Message{}, fmt.Errorf("insert message mention: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Message{}, fmt.Errorf("commit create message: %w", err)
	}
	return message, nil
}

// MessageByID returns one message with author and mentions.
func (s *Store) MessageByID(ctx context.Context, messageID string) (Message, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		WHERE m.id = ?
	`, messageID)
	message, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, err
	}
	messages := []Message{message}
	if err := s.hydrateMessages(ctx, messages); err != nil {
		return Message{}, err
	}
	return messages[0], nil
}

// MessageByAuthorNonce returns the message for an author/nonce pair.
func (s *Store) MessageByAuthorNonce(ctx context.Context, authorID, nonce string) (Message, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		WHERE m.author_id = ? AND m.nonce = ?
	`, authorID, nonce)
	message, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, err
	}
	messages := []Message{message}
	if err := s.hydrateMessages(ctx, messages); err != nil {
		return Message{}, err
	}
	return messages[0], nil
}

// UpdateMessage replaces content/embeds/mentions and sets edited_at.
func (s *Store) UpdateMessage(
	ctx context.Context,
	messageID, content string,
	embeds json.RawMessage,
	mentionEveryone bool,
	mentionIDs []string,
	editedAt time.Time,
) error {
	if len(embeds) == 0 {
		embeds = json.RawMessage(`[]`)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin update message: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx, `
		UPDATE messages
		SET content = ?, embeds = ?, mention_everyone = ?, edited_at = ?
		WHERE id = ?
	`,
		content,
		string(embeds),
		mentionEveryone,
		protocol.FormatTimestamp(editedAt),
		messageID,
	)
	if err != nil {
		return fmt.Errorf("update message: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("updated message rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM message_mentions WHERE message_id = ?`, messageID,
	); err != nil {
		return fmt.Errorf("clear message mentions: %w", err)
	}
	for _, userID := range mentionIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO message_mentions (message_id, user_id) VALUES (?, ?)
			ON CONFLICT DO NOTHING
		`, messageID, userID); err != nil {
			return fmt.Errorf("insert message mention: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit update message: %w", err)
	}
	return nil
}

// DeleteMessage removes a message and cascading rows. It reports whether a row
// existed.
// DeleteMessage removes a message and queues its attachment files for deletion.
// The queue insert and message delete are one transaction; files are never
// unlinked inline.
func (s *Store) DeleteMessage(ctx context.Context, messageID string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin delete message: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	rows, err := tx.QueryContext(ctx, `
		SELECT storage_key FROM attachments WHERE message_id = ?
	`, messageID)
	if err != nil {
		return false, fmt.Errorf("list message attachments: %w", err)
	}
	keys := make([]string, 0, 4)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("scan message attachment: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, fmt.Errorf("iterate message attachments: %w", err)
	}
	_ = rows.Close()

	result, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, messageID)
	if err != nil {
		return false, fmt.Errorf("delete message: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("message delete rows affected: %w", err)
	}
	if affected == 0 {
		return false, nil
	}
	if len(keys) > 0 {
		now := time.Now().UTC().Truncate(time.Millisecond)
		for _, key := range keys {
			if err := enqueueFileDeletionTx(ctx, tx, key, now); err != nil {
				return false, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit delete message: %w", err)
	}
	return true, nil
}

// LastAuthorMessageAt returns the latest message time for an author in a
// channel, or zero when they have not posted there.
func (s *Store) LastAuthorMessageAt(ctx context.Context, channelID, authorID string) (time.Time, error) {
	var raw sql.NullString
	if err := s.db.QueryRowContext(ctx, `
		SELECT MAX(created_at) FROM messages WHERE channel_id = ? AND author_id = ?
	`, channelID, authorID).Scan(&raw); err != nil {
		return time.Time{}, fmt.Errorf("last author message: %w", err)
	}
	if !raw.Valid {
		return time.Time{}, nil
	}
	return protocol.ParseTimestamp(raw.String)
}

// UsersByIDs loads users by ID.
func (s *Store) UsersByIDs(ctx context.Context, userIDs []string) (map[string]User, error) {
	result := make(map[string]User, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(userIDs)), ",")
	args := make([]any, 0, len(userIDs))
	for _, id := range userIDs {
		args = append(args, id)
	}
	//nolint:gosec // placeholders are generated from a slice length; values stay parameterized.
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.id IN (`+placeholders+`)`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("load users: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		result[user.ID] = user
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return result, nil
}

// UserByUsername returns a user by their stored lowercase username.
func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.username = ?`,
		username,
	)
	return scanUser(row)
}

// ListMessages returns a page ordered oldest to newest. Cursor IDs must belong
// to the channel.
func (s *Store) ListMessages(
	ctx context.Context,
	channelID string,
	selector MessageSelector,
	cursorID string,
	limit int,
) (MessagePage, error) {
	var page MessagePage

	cursor, err := s.messageCursor(ctx, channelID, cursorID, selector)
	if err != nil {
		return MessagePage{}, err
	}

	switch selector {
	case MessagesNewest:
		messages, err := s.queryMessages(ctx, `
			SELECT `+messageColumns+` FROM messages m
			WHERE m.channel_id = ?
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT ?
		`, channelID, limit+1)
		if err != nil {
			return MessagePage{}, err
		}
		hasOlder := len(messages) > limit
		if hasOlder {
			messages = messages[:limit]
		}
		reverseMessages(messages)
		page = MessagePage{Items: messages, HasOlder: hasOlder}

	case MessagesBefore:
		if cursor == nil {
			return MessagePage{}, ErrInvalidMessageCursor
		}
		messages, err := s.queryMessages(ctx, `
			SELECT `+messageColumns+` FROM messages m
			WHERE m.channel_id = ?
			  AND (m.created_at < ? OR (m.created_at = ? AND m.id < ?))
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT ?
		`, channelID, protocol.FormatTimestamp(cursor.CreatedAt), protocol.FormatTimestamp(cursor.CreatedAt), cursor.ID, limit+1)
		if err != nil {
			return MessagePage{}, err
		}
		hasOlder := len(messages) > limit
		if hasOlder {
			messages = messages[:limit]
		}
		reverseMessages(messages)
		page = MessagePage{Items: messages, HasOlder: hasOlder, HasNewer: true}

	case MessagesAfter:
		if cursor == nil {
			return MessagePage{}, ErrInvalidMessageCursor
		}
		messages, err := s.queryMessages(ctx, `
			SELECT `+messageColumns+` FROM messages m
			WHERE m.channel_id = ?
			  AND (m.created_at > ? OR (m.created_at = ? AND m.id > ?))
			ORDER BY m.created_at ASC, m.id ASC
			LIMIT ?
		`, channelID, protocol.FormatTimestamp(cursor.CreatedAt), protocol.FormatTimestamp(cursor.CreatedAt), cursor.ID, limit+1)
		if err != nil {
			return MessagePage{}, err
		}
		hasNewer := len(messages) > limit
		if hasNewer {
			messages = messages[:limit]
		}
		page = MessagePage{Items: messages, HasOlder: true, HasNewer: hasNewer}

	case MessagesAround:
		if cursor == nil {
			return MessagePage{}, ErrInvalidMessageCursor
		}
		page, err = s.aroundMessages(ctx, channelID, *cursor, limit)
		if err != nil {
			return MessagePage{}, err
		}

	default:
		return MessagePage{}, fmt.Errorf("unknown message selector %d", selector)
	}

	if len(page.Items) > 0 {
		if err := s.hydrateMessages(ctx, page.Items); err != nil {
			return MessagePage{}, err
		}
	}
	return page, nil
}

func (s *Store) aroundMessages(ctx context.Context, channelID string, cursor messageCursor, limit int) (MessagePage, error) {
	older, err := s.queryMessages(ctx, `
		SELECT `+messageColumns+` FROM messages m
		WHERE m.channel_id = ?
		  AND (m.created_at < ? OR (m.created_at = ? AND m.id < ?))
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT ?
	`, channelID, protocol.FormatTimestamp(cursor.CreatedAt), protocol.FormatTimestamp(cursor.CreatedAt), cursor.ID, limit)
	if err != nil {
		return MessagePage{}, err
	}
	newer, err := s.queryMessages(ctx, `
		SELECT `+messageColumns+` FROM messages m
		WHERE m.channel_id = ?
		  AND (m.created_at > ? OR (m.created_at = ? AND m.id >= ?))
		ORDER BY m.created_at ASC, m.id ASC
		LIMIT ?
	`, channelID, protocol.FormatTimestamp(cursor.CreatedAt), protocol.FormatTimestamp(cursor.CreatedAt), cursor.ID, limit+1)
	if err != nil {
		return MessagePage{}, err
	}

	takeOlder := limit / 2
	if takeOlder > len(older) {
		takeOlder = len(older)
	}
	takeNewer := limit - takeOlder
	if takeNewer > len(newer) {
		takeNewer = len(newer)
	}
	if takeOlder+takeNewer < limit {
		remaining := limit - takeNewer
		if remaining > len(older) {
			remaining = len(older)
		}
		takeOlder = remaining
	}

	selectedOlder := append([]Message(nil), older[:takeOlder]...)
	reverseMessages(selectedOlder)
	items := append(selectedOlder, newer[:takeNewer]...)
	hasOlder := len(older) > takeOlder
	hasNewer := len(newer) > takeNewer
	return MessagePage{Items: items, HasOlder: hasOlder, HasNewer: hasNewer}, nil
}

type messageCursor struct {
	CreatedAt time.Time
	ID        string
}

func (s *Store) messageCursor(ctx context.Context, channelID, messageID string, selector MessageSelector) (*messageCursor, error) {
	if selector == MessagesNewest || messageID == "" {
		return nil, nil
	}
	var raw string
	if err := s.db.QueryRowContext(ctx,
		`SELECT created_at FROM messages WHERE id = ? AND channel_id = ?`,
		messageID, channelID,
	).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrInvalidMessageCursor
		}
		return nil, fmt.Errorf("load message cursor: %w", err)
	}
	createdAt, err := protocol.ParseTimestamp(raw)
	if err != nil {
		return nil, fmt.Errorf("parse message cursor: %w", err)
	}
	return &messageCursor{CreatedAt: createdAt, ID: messageID}, nil
}

func (s *Store) queryMessages(ctx context.Context, query string, args ...any) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	messages := make([]Message, 0, 16)
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return messages, nil
}

func (s *Store) hydrateMessages(ctx context.Context, messages []Message) error {
	if len(messages) == 0 {
		return nil
	}
	authorIDs := make([]string, 0, len(messages))
	messageIDs := make([]string, 0, len(messages))
	seenAuthors := make(map[string]struct{}, len(messages))
	for i := range messages {
		if _, ok := seenAuthors[messages[i].AuthorID]; !ok {
			seenAuthors[messages[i].AuthorID] = struct{}{}
			authorIDs = append(authorIDs, messages[i].AuthorID)
		}
		messageIDs = append(messageIDs, messages[i].ID)
	}
	authors, err := s.UsersByIDs(ctx, authorIDs)
	if err != nil {
		return err
	}
	mentions, err := s.mentionsForMessages(ctx, messageIDs)
	if err != nil {
		return err
	}
	attachments, err := s.AttachmentsByMessageIDs(ctx, messageIDs)
	if err != nil {
		return err
	}
	for i := range messages {
		messages[i].Author = authors[messages[i].AuthorID]
		messages[i].Mentions = mentions[messages[i].ID]
		messages[i].Attachments = attachments[messages[i].ID]
	}
	return nil
}

func (s *Store) mentionsForMessages(ctx context.Context, messageIDs []string) (map[string][]User, error) {
	result := make(map[string][]User)
	if len(messageIDs) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(messageIDs)), ",")
	args := make([]any, 0, len(messageIDs))
	for _, id := range messageIDs {
		args = append(args, id)
	}
	//nolint:gosec // placeholders are generated from a slice length; values stay parameterized.
	rows, err := s.db.QueryContext(ctx, `
		SELECT mm.message_id, mm.user_id
		FROM message_mentions mm
		WHERE mm.message_id IN (`+placeholders+`)
		ORDER BY mm.message_id, mm.rowid
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("load message mentions: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	mentionIDs := make(map[string][]string)
	allUserIDs := make([]string, 0)
	for rows.Next() {
		var messageID, userID string
		if err := rows.Scan(&messageID, &userID); err != nil {
			return nil, fmt.Errorf("scan message mention: %w", err)
		}
		mentionIDs[messageID] = append(mentionIDs[messageID], userID)
		allUserIDs = append(allUserIDs, userID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate message mentions: %w", err)
	}
	users, err := s.UsersByIDs(ctx, allUserIDs)
	if err != nil {
		return nil, err
	}
	for messageID, ids := range mentionIDs {
		for _, id := range ids {
			if user, ok := users[id]; ok {
				result[messageID] = append(result[messageID], user)
			}
		}
	}
	return result, nil
}

func scanMessage(row rowScanner) (Message, error) {
	var (
		message         Message
		embeds          string
		replyTo         sql.NullString
		mentionEveryone int
		createdAt       string
		editedAt        sql.NullString
	)
	if err := row.Scan(
		&message.ID,
		&message.ChannelID,
		&message.AuthorID,
		&message.Content,
		&embeds,
		&replyTo,
		&message.Nonce,
		&mentionEveryone,
		&createdAt,
		&editedAt,
	); err != nil {
		return Message{}, err
	}
	message.Embeds = json.RawMessage(embeds)
	if len(message.Embeds) == 0 {
		message.Embeds = json.RawMessage(`[]`)
	}
	message.ReplyTo = nullableStringValue(replyTo)
	message.MentionEveryone = mentionEveryone == 1
	var err error
	message.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Message{}, fmt.Errorf("parse message created_at: %w", err)
	}
	if editedAt.Valid {
		value, err := protocol.ParseTimestamp(editedAt.String)
		if err != nil {
			return Message{}, fmt.Errorf("parse message edited_at: %w", err)
		}
		message.EditedAt = &value
	}
	return message, nil
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return protocol.FormatTimestamp(*value)
}

func reverseMessages(messages []Message) {
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
}
