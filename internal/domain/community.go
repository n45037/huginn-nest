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

// Package domain holds Fiber-free community logic: rooms, channels, and later
// messages, roles, members, and moderation.
package domain

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	maxNameLength    = 100
	maxTopicLength   = 1024
	maxPosition      = 1000
	maxSlowmode      = 21600
	defaultRoomName  = "Welcome"
	defaultTextName  = "general"
	defaultVoiceName = "General"
	defaultTextTopic = "Say hello."
)

var (
	roomIDPattern    = regexp.MustCompile(`^rm_[0-9A-HJKMNP-TV-Z]{26}$`)
	channelIDPattern = regexp.MustCompile(`^chn_[0-9A-HJKMNP-TV-Z]{26}$`)
)

// CommunityStore is the persistence surface for rooms and channels.
type CommunityStore interface {
	ListRooms(ctx context.Context, offset, limit int) ([]store.Room, int64, error)
	GetRoom(ctx context.Context, roomID string) (store.Room, error)
	CreateRoom(ctx context.Context, room store.Room) (store.Room, error)
	UpdateRoom(ctx context.Context, roomID string, patch store.RoomPatch, now time.Time) (store.Room, error)
	DeleteRoom(ctx context.Context, roomID string) error
	NextRoomPosition(ctx context.Context) (int, error)

	ListChannels(ctx context.Context, roomID string, offset, limit int) ([]store.Channel, int64, error)
	ListAllChannels(ctx context.Context, roomID string) ([]store.Channel, error)
	GetChannel(ctx context.Context, channelID string) (store.Channel, error)
	CreateChannel(ctx context.Context, channel store.Channel) (store.Channel, error)
	UpdateChannel(ctx context.Context, channelID string, patch store.ChannelPatch, now time.Time) (store.Channel, error)
	DeleteChannel(ctx context.Context, channelID string) error
	NextChannelPosition(ctx context.Context, roomID string) (int, error)

	BootstrapCommunity(ctx context.Context, room store.Room, channels []store.Channel, now time.Time) (bool, error)

	CreateMessage(ctx context.Context, message store.Message, mentionIDs, attachmentIDs []string) (store.Message, error)
	MessageByID(ctx context.Context, messageID string) (store.Message, error)
	MessageByAuthorNonce(ctx context.Context, authorID, nonce string) (store.Message, error)
	UpdateMessage(ctx context.Context, messageID, content string, embeds json.RawMessage, mentionEveryone bool, mentionIDs []string, editedAt time.Time) error
	DeleteMessage(ctx context.Context, messageID string) (bool, error)
	LastAuthorMessageAt(ctx context.Context, channelID, authorID string) (time.Time, error)
	ListMessages(ctx context.Context, channelID string, selector store.MessageSelector, cursorID string, limit int) (store.MessagePage, error)
	AddReaction(ctx context.Context, messageID, userID, emoji string, now time.Time) (int, bool, error)
	RemoveReaction(ctx context.Context, messageID, userID, emoji string) (int, bool, error)
	ReactionSummaries(ctx context.Context, messageIDs []string, viewerID string) (map[string][]store.ReactionSummary, error)
	UserByUsername(ctx context.Context, username string) (store.User, error)
}

// Community implements room and channel use cases.
type Community struct {
	store CommunityStore
	now   func() time.Time
}

// NewCommunity builds the community service. A nil clock uses time.Now.
func NewCommunity(store CommunityStore, now func() time.Time) *Community {
	if now == nil {
		now = time.Now
	}
	return &Community{store: store, now: now}
}

// CreateRoomInput is a validated room create request.
type CreateRoomInput struct {
	Name     string
	Position *int
}

// UpdateRoomInput is a partial room update.
type UpdateRoomInput struct {
	Name     *string
	Position *int
}

// CreateChannelInput is a validated channel create request.
type CreateChannelInput struct {
	RoomID          string
	Type            string
	Name            string
	Topic           *string
	Position        *int
	NSFW            *bool
	SlowmodeSeconds *int
}

// UpdateChannelInput is a partial channel update. TopicSet distinguishes an
// omitted topic from an explicit null.
type UpdateChannelInput struct {
	Name            *string
	TopicSet        bool
	Topic           *string
	Position        *int
	NSFW            *bool
	SlowmodeSeconds *int
}

// ListRooms returns a validated page.
func (c *Community) ListRooms(ctx context.Context, offset, limit int) ([]store.Room, int64, error) {
	if offset < 0 {
		return nil, 0, InvalidField("cursor", "must not point before the first item")
	}
	if limit < 1 || limit > 100 {
		return nil, 0, InvalidField("limit", "must be between 1 and 100")
	}
	rooms, total, err := c.store.ListRooms(ctx, offset, limit)
	if err != nil {
		return nil, 0, Internal(err)
	}
	return rooms, total, nil
}

// GetRoom returns one room.
func (c *Community) GetRoom(ctx context.Context, roomID string) (store.Room, error) {
	if err := validateRoomID(roomID); err != nil {
		return store.Room{}, err
	}
	room, err := c.store.GetRoom(ctx, roomID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Room{}, ErrNotFound
	}
	if err != nil {
		return store.Room{}, Internal(err)
	}
	return room, nil
}

// CreateRoom validates and stores a room.
func (c *Community) CreateRoom(ctx context.Context, input CreateRoomInput) (store.Room, error) {
	name, err := normalizeName(input.Name, "name")
	if err != nil {
		return store.Room{}, err
	}
	position, err := c.roomPosition(ctx, input.Position)
	if err != nil {
		return store.Room{}, err
	}
	roomID, err := id.New("rm")
	if err != nil {
		return store.Room{}, Internal(err)
	}
	room, err := c.store.CreateRoom(ctx, store.Room{
		ID:        roomID,
		Name:      name,
		Position:  position,
		CreatedAt: c.now().UTC().Truncate(time.Millisecond),
	})
	if err != nil {
		return store.Room{}, Internal(err)
	}
	return room, nil
}

// UpdateRoom validates and applies a partial room update.
func (c *Community) UpdateRoom(ctx context.Context, roomID string, input UpdateRoomInput) (store.Room, error) {
	if err := validateRoomID(roomID); err != nil {
		return store.Room{}, err
	}
	if input.Name == nil && input.Position == nil {
		return store.Room{}, InvalidField("request", "at least one field is required")
	}
	patch := store.RoomPatch{}
	if input.Name != nil {
		name, err := normalizeName(*input.Name, "name")
		if err != nil {
			return store.Room{}, err
		}
		patch.Name = &name
	}
	if input.Position != nil {
		if err := validatePosition(*input.Position, "position"); err != nil {
			return store.Room{}, err
		}
		patch.Position = input.Position
	}
	room, err := c.store.UpdateRoom(ctx, roomID, patch, c.now().UTC().Truncate(time.Millisecond))
	if errors.Is(err, store.ErrNotFound) {
		return store.Room{}, ErrNotFound
	}
	if err != nil {
		return store.Room{}, Internal(err)
	}
	return room, nil
}

// DeleteRoom removes an empty room.
func (c *Community) DeleteRoom(ctx context.Context, roomID string) error {
	if err := validateRoomID(roomID); err != nil {
		return err
	}
	err := c.store.DeleteRoom(ctx, roomID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, store.ErrRoomNotEmpty):
		return Conflict("room", roomID)
	case err != nil:
		return Internal(err)
	default:
		return nil
	}
}

// ListChannels returns a validated page, optionally filtered by room.
func (c *Community) ListChannels(ctx context.Context, roomID string, offset, limit int) ([]store.Channel, int64, error) {
	if roomID != "" {
		if err := validateRoomID(roomID); err != nil {
			return nil, 0, err
		}
	}
	if offset < 0 {
		return nil, 0, InvalidField("cursor", "must not point before the first item")
	}
	if limit < 1 || limit > 100 {
		return nil, 0, InvalidField("limit", "must be between 1 and 100")
	}
	channels, total, err := c.store.ListChannels(ctx, roomID, offset, limit)
	if err != nil {
		return nil, 0, Internal(err)
	}
	return channels, total, nil
}

// ListAllChannels returns every channel, optionally filtered by room, before
// the caller applies view filtering and pagination.
func (c *Community) ListAllChannels(ctx context.Context, roomID string) ([]store.Channel, error) {
	if roomID != "" {
		if err := validateRoomID(roomID); err != nil {
			return nil, err
		}
	}
	channels, err := c.store.ListAllChannels(ctx, roomID)
	if err != nil {
		return nil, Internal(err)
	}
	return channels, nil
}

// GetChannel returns one channel.
func (c *Community) GetChannel(ctx context.Context, channelID string) (store.Channel, error) {
	if err := validateChannelID(channelID); err != nil {
		return store.Channel{}, err
	}
	channel, err := c.store.GetChannel(ctx, channelID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Channel{}, ErrNotFound
	}
	if err != nil {
		return store.Channel{}, Internal(err)
	}
	return channel, nil
}

// CreateChannel validates and stores a channel.
func (c *Community) CreateChannel(ctx context.Context, input CreateChannelInput) (store.Channel, error) {
	if err := validateRoomID(input.RoomID); err != nil {
		return store.Channel{}, err
	}
	if _, err := c.GetRoom(ctx, input.RoomID); err != nil {
		return store.Channel{}, err
	}
	if err := validateChannelType(input.Type); err != nil {
		return store.Channel{}, err
	}
	name, err := normalizeName(input.Name, "name")
	if err != nil {
		return store.Channel{}, err
	}
	topic, err := normalizeTopic(input.Topic)
	if err != nil {
		return store.Channel{}, err
	}
	position, err := c.channelPosition(ctx, input.RoomID, input.Position)
	if err != nil {
		return store.Channel{}, err
	}
	nsfw := false
	if input.NSFW != nil {
		nsfw = *input.NSFW
	}
	slowmode := 0
	if input.SlowmodeSeconds != nil {
		if err := validateSlowmode(*input.SlowmodeSeconds); err != nil {
			return store.Channel{}, err
		}
		slowmode = *input.SlowmodeSeconds
	}
	channelID, err := id.New("chn")
	if err != nil {
		return store.Channel{}, Internal(err)
	}
	channel, err := c.store.CreateChannel(ctx, store.Channel{
		ID:              channelID,
		RoomID:          input.RoomID,
		Type:            input.Type,
		Name:            name,
		Topic:           topic,
		Position:        position,
		NSFW:            nsfw,
		SlowmodeSeconds: slowmode,
		CreatedAt:       c.now().UTC().Truncate(time.Millisecond),
	})
	if err != nil {
		return store.Channel{}, Internal(err)
	}
	return channel, nil
}

// UpdateChannel validates and applies a partial channel update.
func (c *Community) UpdateChannel(ctx context.Context, channelID string, input UpdateChannelInput) (store.Channel, error) {
	if err := validateChannelID(channelID); err != nil {
		return store.Channel{}, err
	}
	if input.Name == nil && !input.TopicSet && input.Position == nil &&
		input.NSFW == nil && input.SlowmodeSeconds == nil {
		return store.Channel{}, InvalidField("request", "at least one field is required")
	}

	patch := store.ChannelPatch{TopicSet: input.TopicSet}
	if input.Name != nil {
		name, err := normalizeName(*input.Name, "name")
		if err != nil {
			return store.Channel{}, err
		}
		patch.Name = &name
	}
	if input.TopicSet {
		if _, err := normalizeTopic(input.Topic); err != nil {
			return store.Channel{}, err
		}
		patch.Topic = input.Topic
	}
	if input.Position != nil {
		if err := validatePosition(*input.Position, "position"); err != nil {
			return store.Channel{}, err
		}
		patch.Position = input.Position
	}
	if input.NSFW != nil {
		patch.NSFW = input.NSFW
	}
	if input.SlowmodeSeconds != nil {
		if err := validateSlowmode(*input.SlowmodeSeconds); err != nil {
			return store.Channel{}, err
		}
		patch.SlowmodeSeconds = input.SlowmodeSeconds
	}

	channel, err := c.store.UpdateChannel(ctx, channelID, patch, c.now().UTC().Truncate(time.Millisecond))
	if errors.Is(err, store.ErrNotFound) {
		return store.Channel{}, ErrNotFound
	}
	if err != nil {
		return store.Channel{}, Internal(err)
	}
	return channel, nil
}

// DeleteChannel removes a channel.
func (c *Community) DeleteChannel(ctx context.Context, channelID string) error {
	if err := validateChannelID(channelID); err != nil {
		return err
	}
	err := c.store.DeleteChannel(ctx, channelID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return Internal(err)
	}
	return nil
}

// EnsureDefaults creates the default room and channels once and reports whether
// this call did the work.
func (c *Community) EnsureDefaults(ctx context.Context) (bool, error) {
	now := c.now().UTC().Truncate(time.Millisecond)
	roomID, err := id.New("rm")
	if err != nil {
		return false, Internal(err)
	}
	textID, err := id.New("chn")
	if err != nil {
		return false, Internal(err)
	}
	voiceID, err := id.New("chn")
	if err != nil {
		return false, Internal(err)
	}
	topic := defaultTextTopic

	room := store.Room{
		ID:        roomID,
		Name:      defaultRoomName,
		Position:  0,
		CreatedAt: now,
	}
	channels := []store.Channel{
		{
			ID:        textID,
			RoomID:    roomID,
			Type:      "text",
			Name:      defaultTextName,
			Topic:     &topic,
			Position:  0,
			CreatedAt: now,
		},
		{
			ID:        voiceID,
			RoomID:    roomID,
			Type:      "voice",
			Name:      defaultVoiceName,
			Position:  1,
			CreatedAt: now,
		},
	}
	created, err := c.store.BootstrapCommunity(ctx, room, channels, now)
	if err != nil {
		return false, Internal(err)
	}
	return created, nil
}

func (c *Community) roomPosition(ctx context.Context, requested *int) (int, error) {
	if requested != nil {
		if err := validatePosition(*requested, "position"); err != nil {
			return 0, err
		}
		return *requested, nil
	}
	position, err := c.store.NextRoomPosition(ctx)
	if err != nil {
		return 0, Internal(err)
	}
	return position, nil
}

func (c *Community) channelPosition(ctx context.Context, roomID string, requested *int) (int, error) {
	if requested != nil {
		if err := validatePosition(*requested, "position"); err != nil {
			return 0, err
		}
		return *requested, nil
	}
	position, err := c.store.NextChannelPosition(ctx, roomID)
	if err != nil {
		return 0, Internal(err)
	}
	return position, nil
}

func normalizeName(raw, field string) (string, error) {
	name := strings.TrimSpace(raw)
	count := utf8.RuneCountInString(name)
	if count < 1 || count > maxNameLength {
		return "", InvalidField(field, "must be 1-100 characters")
	}
	return name, nil
}

func normalizeTopic(topic *string) (*string, error) {
	if topic == nil {
		return nil, nil
	}
	if utf8.RuneCountInString(*topic) > maxTopicLength {
		return nil, InvalidField("topic", "must be at most 1024 characters")
	}
	value := *topic
	return &value, nil
}

func validatePosition(position int, field string) error {
	if position < 0 || position > maxPosition {
		return InvalidField(field, "must be between 0 and 1000")
	}
	return nil
}

func validateSlowmode(seconds int) error {
	if seconds < 0 || seconds > maxSlowmode {
		return InvalidField("slowmode_seconds", "must be between 0 and 21600")
	}
	return nil
}

func validateChannelType(channelType string) error {
	switch channelType {
	case "text", "voice", "video":
		return nil
	default:
		return InvalidField("type", "must be text, voice, or video")
	}
}

func validateRoomID(roomID string) error {
	if !roomIDPattern.MatchString(roomID) {
		return InvalidField("room_id", "must be a room ID with the rm_ prefix")
	}
	return nil
}

func validateChannelID(channelID string) error {
	if !channelIDPattern.MatchString(channelID) {
		return InvalidField("channel_id", "must be a channel ID with the chn_ prefix")
	}
	return nil
}
