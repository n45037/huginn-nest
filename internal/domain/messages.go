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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	maxMessageLength = 4000
	maxEmbeds        = 10
	maxAttachments   = 10
)

var (
	messageIDPattern    = regexp.MustCompile(`^msg_[0-9A-HJKMNP-TV-Z]{26}$`)
	attachmentIDPattern = regexp.MustCompile(`^att_[0-9A-HJKMNP-TV-Z]{26}$`)
	noncePattern        = regexp.MustCompile(`^[ -~]{16,128}$`)
	embedTypePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	mentionPattern      = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.-])@([a-z0-9](?:[a-z0-9_.-]{0,30}[a-z0-9])?)`)
)

// Embed is the v1 message embed shape. Unknown types are stored unchanged.
type Embed struct {
	Type       string  `json:"type"`
	Provider   string  `json:"provider,omitempty"`
	ProviderID string  `json:"provider_id,omitempty"`
	URL        string  `json:"url"`
	PreviewURL string  `json:"preview_url,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	Title      *string `json:"title"`
	Rating     *string `json:"rating"`
}

// CreateMessageInput is a validated message create request.
type CreateMessageInput struct {
	Content       string
	Nonce         string
	ReplyTo       *string
	Embeds        []Embed
	AttachmentIDs []string
}

// UpdateMessageInput is a partial message edit.
type UpdateMessageInput struct {
	Content   *string
	EmbedsSet bool
	Embeds    []Embed
}

// CreateMessage validates, deduplicates, and stores a channel message. The
// second return value is true for an idempotent nonce replay.
func (c *Community) CreateMessage(
	ctx context.Context,
	channelID string,
	input CreateMessageInput,
	author store.User,
	canMentionEveryone bool,
) (store.Message, bool, error) {
	if err := validateChannelID(channelID); err != nil {
		return store.Message{}, false, err
	}
	channel, err := c.GetChannel(ctx, channelID)
	if err != nil {
		return store.Message{}, false, err
	}
	if err := validateNonce(input.Nonce); err != nil {
		return store.Message{}, false, err
	}
	attachmentIDs, err := validateAttachmentIDs(input.AttachmentIDs)
	if err != nil {
		return store.Message{}, false, err
	}
	content, err := normalizeMessageContent(input.Content)
	if err != nil {
		return store.Message{}, false, err
	}
	embeds, err := normalizeEmbeds(input.Embeds)
	if err != nil {
		return store.Message{}, false, err
	}
	if strings.TrimSpace(content) == "" && len(embeds) == 0 && len(attachmentIDs) == 0 {
		return store.Message{}, false, InvalidField("content", "content, embeds, or attachments are required")
	}
	if input.ReplyTo != nil && !messageIDPattern.MatchString(*input.ReplyTo) {
		return store.Message{}, false, InvalidField("reply_to", "must be a message ID with the msg_ prefix")
	}
	embedsJSON, err := json.Marshal(embeds)
	if err != nil {
		return store.Message{}, false, Internal(err)
	}

	existing, err := c.store.MessageByAuthorNonce(ctx, author.ID, input.Nonce)
	if err == nil {
		if sameMessage(existing, channelID, content, embedsJSON, input.ReplyTo, attachmentIDs) {
			messages := []store.Message{existing}
			if err := c.hydrateReactions(ctx, messages, author.ID); err != nil {
				return store.Message{}, false, err
			}
			return messages[0], true, nil
		}
		return store.Message{}, false, NonceConflict(existing.ID)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.Message{}, false, Internal(err)
	}

	now := c.now().UTC().Truncate(time.Millisecond)
	if channel.SlowmodeSeconds > 0 {
		last, err := c.store.LastAuthorMessageAt(ctx, channelID, author.ID)
		if err != nil {
			return store.Message{}, false, Internal(err)
		}
		if !last.IsZero() {
			elapsed := now.Sub(last)
			delay := time.Duration(channel.SlowmodeSeconds) * time.Second
			if elapsed < delay {
				return store.Message{}, false, RateLimited(int(math.Ceil((delay - elapsed).Seconds())))
			}
		}
	}

	mentions, mentionEveryone, mentionIDs, err := c.parseMentions(ctx, content, canMentionEveryone)
	if err != nil {
		return store.Message{}, false, err
	}
	messageID, err := id.New("msg")
	if err != nil {
		return store.Message{}, false, Internal(err)
	}
	message := store.Message{
		ID:              messageID,
		ChannelID:       channelID,
		AuthorID:        author.ID,
		Content:         content,
		Embeds:          embedsJSON,
		ReplyTo:         input.ReplyTo,
		Nonce:           input.Nonce,
		MentionEveryone: mentionEveryone,
		CreatedAt:       now,
		Author:          author,
		Mentions:        mentions,
	}
	created, err := c.store.CreateMessage(ctx, message, mentionIDs, attachmentIDs)
	if errors.Is(err, store.ErrNonceExists) {
		existing, lookupErr := c.store.MessageByAuthorNonce(ctx, author.ID, input.Nonce)
		if lookupErr != nil {
			return store.Message{}, false, Internal(lookupErr)
		}
		if sameMessage(existing, channelID, content, embedsJSON, input.ReplyTo, attachmentIDs) {
			messages := []store.Message{existing}
			if err := c.hydrateReactions(ctx, messages, author.ID); err != nil {
				return store.Message{}, false, err
			}
			return messages[0], true, nil
		}
		return store.Message{}, false, NonceConflict(existing.ID)
	}
	if errors.Is(err, store.ErrAttachmentUnavailable) {
		return store.Message{}, false, InvalidField("attachment_ids", "must refer to your unattached uploads in this channel")
	}
	if err != nil {
		return store.Message{}, false, Internal(err)
	}
	hydrated, err := c.store.MessageByID(ctx, created.ID)
	if err != nil {
		return store.Message{}, false, Internal(err)
	}
	messages := []store.Message{hydrated}
	if err := c.hydrateReactions(ctx, messages, author.ID); err != nil {
		return store.Message{}, false, err
	}
	return messages[0], false, nil
}

// GetMessage returns a message in a channel with viewer-relative reactions.
func (c *Community) GetMessage(ctx context.Context, channelID, messageID, viewerID string) (store.Message, error) {
	if err := validateChannelID(channelID); err != nil {
		return store.Message{}, err
	}
	if err := validateMessageID(messageID); err != nil {
		return store.Message{}, err
	}
	if _, err := c.GetChannel(ctx, channelID); err != nil {
		return store.Message{}, err
	}
	message, err := c.store.MessageByID(ctx, messageID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && message.ChannelID != channelID) {
		return store.Message{}, ErrNotFound
	}
	if err != nil {
		return store.Message{}, Internal(err)
	}
	messages := []store.Message{message}
	if err := c.hydrateReactions(ctx, messages, viewerID); err != nil {
		return store.Message{}, err
	}
	return messages[0], nil
}

// ListMessages returns a validated message page with viewer-relative reactions.
func (c *Community) ListMessages(
	ctx context.Context,
	channelID string,
	selector store.MessageSelector,
	cursorID string,
	limit int,
	viewerID string,
) (store.MessagePage, error) {
	if err := validateChannelID(channelID); err != nil {
		return store.MessagePage{}, err
	}
	if cursorID != "" {
		if err := validateMessageID(cursorID); err != nil {
			return store.MessagePage{}, ErrInvalidCursor
		}
	}
	if limit < 1 || limit > 100 {
		return store.MessagePage{}, InvalidField("limit", "must be between 1 and 100")
	}
	if _, err := c.GetChannel(ctx, channelID); err != nil {
		return store.MessagePage{}, err
	}
	page, err := c.store.ListMessages(ctx, channelID, selector, cursorID, limit)
	if errors.Is(err, store.ErrInvalidMessageCursor) {
		return store.MessagePage{}, ErrInvalidCursor
	}
	if err != nil {
		return store.MessagePage{}, Internal(err)
	}
	if err := c.hydrateReactions(ctx, page.Items, viewerID); err != nil {
		return store.MessagePage{}, err
	}
	return page, nil
}

// UpdateMessage edits a message. canManage is true for MANAGE_MESSAGES.
func (c *Community) UpdateMessage(
	ctx context.Context,
	channelID, messageID string,
	input UpdateMessageInput,
	author store.User,
	canManage bool,
	canMentionEveryone bool,
) (store.Message, error) {
	if err := validateChannelID(channelID); err != nil {
		return store.Message{}, err
	}
	if err := validateMessageID(messageID); err != nil {
		return store.Message{}, err
	}
	message, err := c.GetMessage(ctx, channelID, messageID, author.ID)
	if err != nil {
		return store.Message{}, err
	}
	if message.AuthorID != author.ID && !canManage {
		return store.Message{}, ErrForbidden
	}
	if input.Content == nil && !input.EmbedsSet {
		return store.Message{}, InvalidField("request", "at least one field is required")
	}

	content := message.Content
	if input.Content != nil {
		content, err = normalizeMessageContent(*input.Content)
		if err != nil {
			return store.Message{}, err
		}
	}
	embedsJSON := message.Embeds
	if input.EmbedsSet {
		embeds, err := normalizeEmbeds(input.Embeds)
		if err != nil {
			return store.Message{}, err
		}
		embedsJSON, err = json.Marshal(embeds)
		if err != nil {
			return store.Message{}, Internal(err)
		}
	}
	if strings.TrimSpace(content) == "" && len(normalizeRawEmbeds(embedsJSON)) == 0 {
		return store.Message{}, InvalidField("content", "content or embeds are required")
	}

	_, mentionEveryone, mentionIDs, err := c.parseMentions(ctx, content, canMentionEveryone)
	if err != nil {
		return store.Message{}, err
	}
	editedAt := c.now().UTC().Truncate(time.Millisecond)
	if err := c.store.UpdateMessage(ctx, messageID, content, embedsJSON, mentionEveryone, mentionIDs, editedAt); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Message{}, ErrNotFound
		}
		return store.Message{}, Internal(err)
	}
	updated, err := c.store.MessageByID(ctx, messageID)
	if err != nil {
		return store.Message{}, Internal(err)
	}
	messages := []store.Message{updated}
	if err := c.hydrateReactions(ctx, messages, author.ID); err != nil {
		return store.Message{}, err
	}
	return messages[0], nil
}

// DeleteMessage removes a message. A missing message in a visible channel is a
// successful no-op. canManage is true for MANAGE_MESSAGES.
func (c *Community) DeleteMessage(
	ctx context.Context,
	channelID, messageID string,
	author store.User,
	canManage bool,
) (bool, error) {
	if err := validateChannelID(channelID); err != nil {
		return false, err
	}
	if err := validateMessageID(messageID); err != nil {
		return false, err
	}
	if _, err := c.GetChannel(ctx, channelID); err != nil {
		return false, err
	}
	message, err := c.store.MessageByID(ctx, messageID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, Internal(err)
	}
	if message.ChannelID != channelID {
		return false, nil
	}
	if message.AuthorID != author.ID && !canManage {
		return false, ErrForbidden
	}
	deleted, err := c.store.DeleteMessage(ctx, messageID)
	if err != nil {
		return false, Internal(err)
	}
	return deleted, nil
}

// AddReaction records the user's reaction and returns the count after the
// change and whether it changed.
func (c *Community) AddReaction(ctx context.Context, channelID, messageID, userID, emoji string) (int, bool, error) {
	if err := c.validateReactionTarget(ctx, channelID, messageID, userID, emoji); err != nil {
		return 0, false, err
	}
	count, changed, err := c.store.AddReaction(ctx, messageID, userID, emoji, c.now().UTC().Truncate(time.Millisecond))
	if err != nil {
		return 0, false, Internal(err)
	}
	return count, changed, nil
}

// RemoveReaction removes the user's reaction and returns the count after the
// change and whether it changed.
func (c *Community) RemoveReaction(ctx context.Context, channelID, messageID, userID, emoji string) (int, bool, error) {
	if err := c.validateReactionTarget(ctx, channelID, messageID, userID, emoji); err != nil {
		return 0, false, err
	}
	count, changed, err := c.store.RemoveReaction(ctx, messageID, userID, emoji)
	if err != nil {
		return 0, false, Internal(err)
	}
	return count, changed, nil
}

func (c *Community) validateReactionTarget(ctx context.Context, channelID, messageID, userID, emoji string) error {
	if err := validateChannelID(channelID); err != nil {
		return err
	}
	if err := validateMessageID(messageID); err != nil {
		return err
	}
	if err := validateEmoji(emoji); err != nil {
		return err
	}
	if _, err := c.GetMessage(ctx, channelID, messageID, userID); err != nil {
		return err
	}
	return nil
}

func (c *Community) hydrateReactions(ctx context.Context, messages []store.Message, viewerID string) error {
	if len(messages) == 0 {
		return nil
	}
	messageIDs := make([]string, 0, len(messages))
	for _, message := range messages {
		messageIDs = append(messageIDs, message.ID)
	}
	summaries, err := c.store.ReactionSummaries(ctx, messageIDs, viewerID)
	if err != nil {
		return Internal(err)
	}
	for i := range messages {
		messages[i].Reactions = summaries[messages[i].ID]
	}
	return nil
}

func validateEmoji(emoji string) error {
	if !utf8.ValidString(emoji) {
		return InvalidField("emoji", "must be valid UTF-8")
	}
	count := utf8.RuneCountInString(emoji)
	if count < 1 || count > 64 {
		return InvalidField("emoji", "must be 1-64 characters")
	}
	for _, r := range emoji {
		if unicode.IsControl(r) {
			return InvalidField("emoji", "must not contain control characters")
		}
	}
	return nil
}

func (c *Community) parseMentions(ctx context.Context, content string, canEveryone bool) ([]store.User, bool, []string, error) {
	if content == "" {
		return []store.User{}, false, nil, nil
	}
	matches := mentionPattern.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return []store.User{}, false, nil, nil
	}

	seen := make(map[string]struct{}, len(matches))
	users := make([]store.User, 0, len(matches))
	ids := make([]string, 0, len(matches))
	mentionEveryone := false
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		username := strings.ToLower(match[1])
		if username == "everyone" {
			if canEveryone {
				mentionEveryone = true
			}
			continue
		}
		if _, ok := seen[username]; ok {
			continue
		}
		seen[username] = struct{}{}
		user, err := c.store.UserByUsername(ctx, username)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, false, nil, Internal(err)
		}
		users = append(users, user)
		ids = append(ids, user.ID)
	}
	return users, mentionEveryone, ids, nil
}

func normalizeMessageContent(content string) (string, error) {
	if utf8.RuneCountInString(content) > maxMessageLength {
		return "", InvalidField("content", "must be at most 4000 characters")
	}
	return content, nil
}

func validateNonce(nonce string) error {
	if !noncePattern.MatchString(nonce) {
		return InvalidField("nonce", "must be 16-128 printable ASCII characters")
	}
	return nil
}

func validateAttachmentIDs(ids []string) ([]string, error) {
	if len(ids) > maxAttachments {
		return nil, InvalidField("attachment_ids", "must contain at most 10 IDs")
	}
	seen := make(map[string]struct{}, len(ids))
	for _, attachmentID := range ids {
		if !attachmentIDPattern.MatchString(attachmentID) {
			return nil, InvalidField("attachment_ids", "must contain attachment IDs with the att_ prefix")
		}
		if _, ok := seen[attachmentID]; ok {
			return nil, InvalidField("attachment_ids", "must be unique")
		}
		seen[attachmentID] = struct{}{}
	}
	return ids, nil
}

func validateMessageID(messageID string) error {
	if !messageIDPattern.MatchString(messageID) {
		return InvalidField("message_id", "must be a message ID with the msg_ prefix")
	}
	return nil
}

func normalizeEmbeds(input []Embed) ([]Embed, error) {
	if len(input) > maxEmbeds {
		return nil, InvalidField("embeds", "must contain at most 10 embeds")
	}
	embeds := make([]Embed, 0, len(input))
	for i := range input {
		embed := input[i]
		if err := validateEmbed(embed); err != nil {
			return nil, err
		}
		embeds = append(embeds, embed)
	}
	return embeds, nil
}

func normalizeRawEmbeds(raw json.RawMessage) []Embed {
	var embeds []Embed
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, &embeds); err != nil {
		return nil
	}
	return embeds
}

func validateEmbed(embed Embed) error {
	if len(embed.Type) < 1 || len(embed.Type) > 32 || !embedTypePattern.MatchString(embed.Type) {
		return InvalidField("embeds.type", "must be a lowercase type of 1-32 characters")
	}
	if err := validateHTTPSURL(embed.URL); err != nil {
		return InvalidField("embeds.url", "must be an absolute HTTPS URL")
	}
	if embed.Provider != "" && (len(embed.Provider) < 1 || len(embed.Provider) > 64) {
		return InvalidField("embeds.provider", "must be at most 64 characters")
	}
	if embed.ProviderID != "" && (len(embed.ProviderID) < 1 || len(embed.ProviderID) > 128) {
		return InvalidField("embeds.provider_id", "must be at most 128 characters")
	}
	if embed.PreviewURL != "" {
		if err := validateHTTPSURL(embed.PreviewURL); err != nil {
			return InvalidField("embeds.preview_url", "must be an absolute HTTPS URL")
		}
	}
	if embed.Width != 0 && (embed.Width < 1 || embed.Width > 20000) {
		return InvalidField("embeds.width", "must be between 1 and 20000")
	}
	if embed.Height != 0 && (embed.Height < 1 || embed.Height > 20000) {
		return InvalidField("embeds.height", "must be between 1 and 20000")
	}
	if embed.Title != nil && len(*embed.Title) > 256 {
		return InvalidField("embeds.title", "must be at most 256 characters")
	}
	if embed.Rating != nil && len(*embed.Rating) > 32 {
		return InvalidField("embeds.rating", "must be at most 32 characters")
	}

	if embed.Type == "gif" {
		if embed.Provider == "" || embed.ProviderID == "" || embed.PreviewURL == "" ||
			embed.Width == 0 || embed.Height == 0 || embed.Title == nil || embed.Rating == nil {
			return InvalidField("embeds", "gif embeds require provider, provider_id, preview_url, width, height, title, and rating")
		}
	}
	return nil
}

func validateHTTPSURL(raw string) error {
	if len(raw) == 0 || len(raw) > 2048 {
		return errors.New("invalid URL length")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return errors.New("not an absolute HTTPS URL")
	}
	return nil
}

func sameMessage(existing store.Message, channelID, content string, embeds json.RawMessage, replyTo *string, attachmentIDs []string) bool {
	if existing.ChannelID != channelID || existing.Content != content {
		return false
	}
	if !bytes.Equal(existing.Embeds, embeds) {
		return false
	}
	switch {
	case existing.ReplyTo == nil && replyTo == nil:
	case existing.ReplyTo != nil && replyTo != nil:
		if *existing.ReplyTo != *replyTo {
			return false
		}
	default:
		return false
	}
	if len(existing.Attachments) != len(attachmentIDs) {
		return false
	}
	existingIDs := make(map[string]struct{}, len(existing.Attachments))
	for _, attachment := range existing.Attachments {
		existingIDs[attachment.ID] = struct{}{}
	}
	for _, attachmentID := range attachmentIDs {
		if _, ok := existingIDs[attachmentID]; !ok {
			return false
		}
	}
	return true
}
