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

package attachments

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // Register the GIF decoder for dimension detection.
	_ "image/jpeg" // Register the JPEG decoder for dimension detection.
	_ "image/png"  // Register the PNG decoder for dimension detection.
	"io"
	"mime"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/huginn/huginn-nest/internal/id"
	"github.com/huginn/huginn-nest/internal/store"
)

var (
	// ErrUnsupportedType means the media type is not allowed.
	ErrUnsupportedType = errors.New("attachments: unsupported content type")
	// ErrInvalidFilename means the filename is unsafe or out of bounds.
	ErrInvalidFilename = errors.New("attachments: invalid filename")
	// ErrInvalidImage means an image could not be decoded.
	ErrInvalidImage = errors.New("attachments: invalid image")
)

// MetadataStore is the attachment metadata persistence surface.
type MetadataStore interface {
	CreateAttachment(ctx context.Context, attachment store.Attachment) (store.Attachment, error)
	AttachmentByID(ctx context.Context, attachmentID string) (store.Attachment, error)
}

// Service validates, stores, and reads attachment files and metadata.
type Service struct {
	store MetadataStore
	files *Storage
	now   func() time.Time
}

// UploadInput is one validated multipart upload.
type UploadInput struct {
	ChannelID   string
	UploaderID  string
	Filename    string
	ContentType string
	Reader      io.Reader
}

// NewService builds the attachment service. A nil clock uses time.Now.
func NewService(store MetadataStore, files *Storage, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, files: files, now: now}
}

// Upload validates and stores one file and its metadata.
func (s *Service) Upload(ctx context.Context, input UploadInput) (store.Attachment, error) {
	filename, err := sanitizeFilename(input.Filename)
	if err != nil {
		return store.Attachment{}, err
	}
	contentType, err := normalizeContentType(input.ContentType)
	if err != nil {
		return store.Attachment{}, err
	}

	storageKey, size, err := s.files.Save(input.Reader, MaxBytes)
	if err != nil {
		return store.Attachment{}, err
	}
	width, height, err := s.imageDimensions(contentType, storageKey)
	if err != nil {
		_ = s.files.Delete(storageKey)
		return store.Attachment{}, err
	}

	attachmentID, err := id.New("att")
	if err != nil {
		_ = s.files.Delete(storageKey)
		return store.Attachment{}, err
	}
	attachment, err := s.store.CreateAttachment(ctx, store.Attachment{
		ID:          attachmentID,
		ChannelID:   input.ChannelID,
		UploaderID:  input.UploaderID,
		Filename:    filename,
		ContentType: contentType,
		SizeBytes:   size,
		StorageKey:  storageKey,
		Width:       width,
		Height:      height,
		CreatedAt:   s.now().UTC().Truncate(time.Millisecond),
	})
	if err != nil {
		_ = s.files.Delete(storageKey)
		return store.Attachment{}, err
	}
	return attachment, nil
}

// Open returns metadata and an open file handle for download.
func (s *Service) Open(ctx context.Context, attachmentID string) (store.Attachment, *os.File, error) {
	attachment, err := s.store.AttachmentByID(ctx, attachmentID)
	if err != nil {
		return store.Attachment{}, nil, err
	}
	file, err := s.files.Open(attachment.StorageKey)
	if err != nil {
		return store.Attachment{}, nil, err
	}
	return attachment, file, nil
}

func (s *Service) imageDimensions(contentType, storageKey string) (*int, *int, error) {
	switch contentType {
	case "image/png", "image/jpeg", "image/gif":
	default:
		return nil, nil, nil
	}
	file, err := s.files.Open(storageKey)
	if err != nil {
		return nil, nil, fmt.Errorf("open uploaded image: %w", err)
	}
	defer func() {
		_ = file.Close()
	}()
	config, _, err := image.DecodeConfig(file)
	if err != nil {
		return nil, nil, ErrInvalidImage
	}
	width, height := config.Width, config.Height
	return &width, &height, nil
}

func sanitizeFilename(raw string) (string, error) {
	name := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", ErrInvalidFilename
	}
	if utf8.RuneCountInString(name) > MaxFilenameRunes {
		return "", ErrInvalidFilename
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) {
			return "", ErrInvalidFilename
		}
	}
	return name, nil
}

func normalizeContentType(raw string) (string, error) {
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", ErrUnsupportedType
	}
	mediaType = strings.ToLower(mediaType)
	if _, ok := allowedContentTypes[mediaType]; !ok {
		return "", ErrUnsupportedType
	}
	return mediaType, nil
}

var allowedContentTypes = map[string]struct{}{
	"image/png":        {},
	"image/jpeg":       {},
	"image/gif":        {},
	"video/mp4":        {},
	"video/webm":       {},
	"video/quicktime":  {},
	"audio/mpeg":       {},
	"audio/ogg":        {},
	"audio/wav":        {},
	"audio/mp4":        {},
	"application/pdf":  {},
	"application/zip":  {},
	"application/gzip": {},
	"text/plain":       {},
}
