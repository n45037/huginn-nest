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

const metaCommunityBootstrapped = "community_bootstrapped"

// ErrRoomNotEmpty is returned when deleting a room that still has channels.
var ErrRoomNotEmpty = errors.New("store: room still contains channels")

// Room is a grouping of channels.
type Room struct {
	ID        string
	Name      string
	Position  int
	CreatedAt time.Time
}

// Channel is a text, voice, or video channel inside a room.
type Channel struct {
	ID              string
	RoomID          string
	Type            string
	Name            string
	Topic           *string
	Position        int
	NSFW            bool
	SlowmodeSeconds int
	CreatedAt       time.Time
}

// RoomPatch is a partial room update. Nil fields are unchanged.
type RoomPatch struct {
	Name     *string
	Position *int
}

// ChannelPatch is a partial channel update. TopicSet distinguishes an omitted
// topic from an explicit null that clears it.
type ChannelPatch struct {
	Name            *string
	TopicSet        bool
	Topic           *string
	Position        *int
	NSFW            *bool
	SlowmodeSeconds *int
}

// ListRooms returns a page ordered by ascending position and total row count.
func (s *Store) ListRooms(ctx context.Context, offset, limit int) ([]Room, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count rooms: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, position, created_at
		FROM rooms
		ORDER BY position ASC, id ASC
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list rooms: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	rooms := make([]Room, 0, limit)
	for rows.Next() {
		var (
			room      Room
			createdAt string
		)
		if err := rows.Scan(&room.ID, &room.Name, &room.Position, &createdAt); err != nil {
			return nil, 0, fmt.Errorf("scan room: %w", err)
		}
		room.CreatedAt, err = protocol.ParseTimestamp(createdAt)
		if err != nil {
			return nil, 0, fmt.Errorf("parse room created_at: %w", err)
		}
		rooms = append(rooms, room)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate rooms: %w", err)
	}
	return rooms, total, nil
}

// GetRoom returns one room.
func (s *Store) GetRoom(ctx context.Context, roomID string) (Room, error) {
	var (
		room      Room
		createdAt string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, position, created_at
		FROM rooms
		WHERE id = ?
	`, roomID).Scan(&room.ID, &room.Name, &room.Position, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Room{}, ErrNotFound
	}
	if err != nil {
		return Room{}, fmt.Errorf("get room: %w", err)
	}
	room.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Room{}, fmt.Errorf("parse room created_at: %w", err)
	}
	return room, nil
}

// CreateRoom inserts a room.
func (s *Store) CreateRoom(ctx context.Context, room Room) (Room, error) {
	now := protocol.FormatTimestamp(room.CreatedAt)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO rooms (id, name, position, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
	`, room.ID, room.Name, room.Position, now, now); err != nil {
		return Room{}, fmt.Errorf("create room: %w", err)
	}
	return room, nil
}

// UpdateRoom applies a partial update and returns the room.
func (s *Store) UpdateRoom(ctx context.Context, roomID string, patch RoomPatch, now time.Time) (Room, error) {
	room, err := s.GetRoom(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if patch.Name != nil {
		room.Name = *patch.Name
	}
	if patch.Position != nil {
		room.Position = *patch.Position
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE rooms SET name = ?, position = ?, updated_at = ? WHERE id = ?
	`, room.Name, room.Position, protocol.FormatTimestamp(now), roomID); err != nil {
		return Room{}, fmt.Errorf("update room: %w", err)
	}
	return room, nil
}

// DeleteRoom removes an empty room. It refuses to delete a room with channels.
func (s *Store) DeleteRoom(ctx context.Context, roomID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete room: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var channels int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM channels WHERE room_id = ?`, roomID,
	).Scan(&channels); err != nil {
		return fmt.Errorf("count room channels: %w", err)
	}
	if channels > 0 {
		return ErrRoomNotEmpty
	}

	result, err := tx.ExecContext(ctx, `DELETE FROM rooms WHERE id = ?`, roomID)
	if err != nil {
		return fmt.Errorf("delete room: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("room delete rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete room: %w", err)
	}
	return nil
}

// NextRoomPosition returns the append position for a new room, capped at the
// protocol maximum.
func (s *Store) NextRoomPosition(ctx context.Context) (int, error) {
	return s.nextPosition(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM rooms`)
}

// ListChannels returns a page ordered by room position, channel position, and
// ID. An empty roomID lists every channel.
func (s *Store) ListChannels(ctx context.Context, roomID string, offset, limit int) ([]Channel, int64, error) {
	var (
		total int64
		err   error
	)
	if roomID == "" {
		err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM channels`).Scan(&total)
	} else {
		err = s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM channels WHERE room_id = ?`, roomID,
		).Scan(&total)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("count channels: %w", err)
	}

	query := `
		SELECT c.id, c.room_id, c.type, c.name, c.topic, c.position,
		       c.nsfw, c.slowmode_seconds, c.created_at
		FROM channels c
		JOIN rooms r ON r.id = c.room_id
	`
	args := make([]any, 0, 3)
	if roomID != "" {
		query += ` WHERE c.room_id = ?`
		args = append(args, roomID)
	}
	query += ` ORDER BY r.position ASC, c.position ASC, c.id ASC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list channels: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	channels := make([]Channel, 0, limit)
	for rows.Next() {
		channel, err := scanChannel(rows)
		if err != nil {
			return nil, 0, err
		}
		channels = append(channels, channel)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate channels: %w", err)
	}
	return channels, total, nil
}

// ListAllChannels returns every channel in the same order as ListChannels,
// without pagination. The permission layer uses it to filter hidden channels.
func (s *Store) ListAllChannels(ctx context.Context, roomID string) ([]Channel, error) {
	query := `
		SELECT c.id, c.room_id, c.type, c.name, c.topic, c.position,
		       c.nsfw, c.slowmode_seconds, c.created_at
		FROM channels c
		JOIN rooms r ON r.id = c.room_id
	`
	args := make([]any, 0, 1)
	if roomID != "" {
		query += ` WHERE c.room_id = ?`
		args = append(args, roomID)
	}
	query += ` ORDER BY r.position ASC, c.position ASC, c.id ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list all channels: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	channels := make([]Channel, 0, 16)
	for rows.Next() {
		channel, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate all channels: %w", err)
	}
	return channels, nil
}

// GetChannel returns one channel.
func (s *Store) GetChannel(ctx context.Context, channelID string) (Channel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, room_id, type, name, topic, position, nsfw, slowmode_seconds, created_at
		FROM channels
		WHERE id = ?
	`, channelID)
	channel, err := scanChannel(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	if err != nil {
		return Channel{}, err
	}
	return channel, nil
}

// CreateChannel inserts a channel.
func (s *Store) CreateChannel(ctx context.Context, channel Channel) (Channel, error) {
	now := protocol.FormatTimestamp(channel.CreatedAt)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO channels (id, room_id, type, name, topic, position, nsfw, slowmode_seconds, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		channel.ID,
		channel.RoomID,
		channel.Type,
		channel.Name,
		nullableString(channel.Topic),
		channel.Position,
		channel.NSFW,
		channel.SlowmodeSeconds,
		now,
		now,
	); err != nil {
		return Channel{}, fmt.Errorf("create channel: %w", err)
	}
	return channel, nil
}

// UpdateChannel applies a partial update and returns the channel.
func (s *Store) UpdateChannel(ctx context.Context, channelID string, patch ChannelPatch, now time.Time) (Channel, error) {
	channel, err := s.GetChannel(ctx, channelID)
	if err != nil {
		return Channel{}, err
	}
	if patch.Name != nil {
		channel.Name = *patch.Name
	}
	if patch.TopicSet {
		channel.Topic = patch.Topic
	}
	if patch.Position != nil {
		channel.Position = *patch.Position
	}
	if patch.NSFW != nil {
		channel.NSFW = *patch.NSFW
	}
	if patch.SlowmodeSeconds != nil {
		channel.SlowmodeSeconds = *patch.SlowmodeSeconds
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE channels
		SET name = ?, topic = ?, position = ?, nsfw = ?, slowmode_seconds = ?, updated_at = ?
		WHERE id = ?
	`,
		channel.Name,
		nullableString(channel.Topic),
		channel.Position,
		channel.NSFW,
		channel.SlowmodeSeconds,
		protocol.FormatTimestamp(now),
		channelID,
	); err != nil {
		return Channel{}, fmt.Errorf("update channel: %w", err)
	}
	return channel, nil
}

// DeleteChannel removes a channel.
// DeleteChannel removes a channel and queues its attachment files for deletion.
func (s *Store) DeleteChannel(ctx context.Context, channelID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete channel: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	rows, err := tx.QueryContext(ctx, `
		SELECT storage_key FROM attachments WHERE channel_id = ?
	`, channelID)
	if err != nil {
		return fmt.Errorf("list channel attachments: %w", err)
	}
	keys := make([]string, 0, 4)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan channel attachment: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate channel attachments: %w", err)
	}
	_ = rows.Close()

	result, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, channelID)
	if err != nil {
		return fmt.Errorf("delete channel: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("channel delete rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	if len(keys) > 0 {
		now := time.Now().UTC().Truncate(time.Millisecond)
		for _, key := range keys {
			if err := enqueueFileDeletionTx(ctx, tx, key, now); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete channel: %w", err)
	}
	return nil
}

// NextChannelPosition returns the append position within a room, capped at the
// protocol maximum.
func (s *Store) NextChannelPosition(ctx context.Context, roomID string) (int, error) {
	return s.nextPosition(ctx,
		`SELECT COALESCE(MAX(position), -1) + 1 FROM channels WHERE room_id = ?`,
		roomID,
	)
}

// BootstrapCommunity creates the default room and channels exactly once. It
// records a marker in nest_meta so deleting the defaults does not recreate them.
func (s *Store) BootstrapCommunity(ctx context.Context, room Room, channels []Channel, now time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin community bootstrap: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var exists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM nest_meta WHERE key = ?)
	`, metaCommunityBootstrapped).Scan(&exists); err != nil {
		return false, fmt.Errorf("check community bootstrap: %w", err)
	}
	if exists {
		return false, nil
	}

	roomCreated := protocol.FormatTimestamp(room.CreatedAt)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO rooms (id, name, position, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
	`, room.ID, room.Name, room.Position, roomCreated, roomCreated); err != nil {
		return false, fmt.Errorf("insert default room: %w", err)
	}

	for _, channel := range channels {
		created := protocol.FormatTimestamp(channel.CreatedAt)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO channels (id, room_id, type, name, topic, position, nsfw, slowmode_seconds, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			channel.ID,
			channel.RoomID,
			channel.Type,
			channel.Name,
			nullableString(channel.Topic),
			channel.Position,
			channel.NSFW,
			channel.SlowmodeSeconds,
			created,
			created,
		); err != nil {
			return false, fmt.Errorf("insert default channel: %w", err)
		}
	}

	if err := setMetaTx(ctx, tx, metaCommunityBootstrapped, "1", now); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit community bootstrap: %w", err)
	}
	return true, nil
}

func (s *Store) nextPosition(ctx context.Context, query string, args ...any) (int, error) {
	var position int
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&position); err != nil {
		return 0, fmt.Errorf("next position: %w", err)
	}
	if position > 1000 {
		position = 1000
	}
	return position, nil
}

func scanChannel(row rowScanner) (Channel, error) {
	var (
		channel   Channel
		topic     sql.NullString
		nsfw      int
		createdAt string
	)
	if err := row.Scan(
		&channel.ID,
		&channel.RoomID,
		&channel.Type,
		&channel.Name,
		&topic,
		&channel.Position,
		&nsfw,
		&channel.SlowmodeSeconds,
		&createdAt,
	); err != nil {
		return Channel{}, err
	}
	channel.Topic = nullableStringValue(topic)
	channel.NSFW = nsfw == 1
	var err error
	channel.CreatedAt, err = protocol.ParseTimestamp(createdAt)
	if err != nil {
		return Channel{}, fmt.Errorf("parse channel created_at: %w", err)
	}
	return channel, nil
}
