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

package http

import (
	"bufio"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/attachments"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/store"
)

type attachmentResponse struct {
	ID          string  `json:"id"`
	MessageID   *string `json:"message_id"`
	Filename    string  `json:"filename"`
	ContentType string  `json:"content_type"`
	SizeBytes   int64   `json:"size_bytes"`
	Width       *int    `json:"width"`
	Height      *int    `json:"height"`
	URL         string  `json:"url"`
}

func attachmentJSON(attachment store.Attachment) attachmentResponse {
	return attachmentResponse{
		ID:          attachment.ID,
		MessageID:   attachment.MessageID,
		Filename:    attachment.Filename,
		ContentType: attachment.ContentType,
		SizeBytes:   attachment.SizeBytes,
		Width:       attachment.Width,
		Height:      attachment.Height,
		URL:         "/api/v1/attachments/" + attachment.ID,
	}
}

func (s *server) uploadAttachment(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	channelID := c.Params("channel_id")
	if _, err := s.requireChannelPermission(c, channelID, permissions.SendMessages); err != nil {
		return err
	}
	if allowed, retryAfter := s.uploadLimit.allow(principal.User.ID); !allowed {
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(retryAfter))
		return writeAPIError(c,
			fiber.StatusTooManyRequests,
			"rate_limited",
			"Too many uploads.",
			map[string]any{"retry_after": retryAfter},
		)
	}

	mediaType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || mediaType != "multipart/form-data" {
		return writeAPIError(c,
			fiber.StatusUnsupportedMediaType,
			"unsupported_media_type",
			"Content type must be multipart/form-data.",
			map[string]any{"accepted": []string{"multipart/form-data"}},
		)
	}

	form, err := c.MultipartForm()
	if err != nil {
		var fiberErr *fiber.Error
		if errors.As(err, &fiberErr) {
			return fiberErr
		}
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The multipart body is invalid.",
			nil,
		)
	}
	files := form.File["file"]
	if len(files) != 1 {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"Exactly one file part is required.",
			map[string]any{"field": "file"},
		)
	}
	header := files[0]
	if header.Size > attachments.MaxBytes {
		return attachmentTooLarge(c)
	}
	file, err := header.Open()
	if err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The file part could not be read.",
			map[string]any{"field": "file"},
		)
	}
	defer func() {
		_ = file.Close()
	}()

	contentType := sniffContentType(file, header.Header.Get(fiber.HeaderContentType))
	attachment, err := s.attachments.Upload(c.Context(), attachments.UploadInput{
		ChannelID:   channelID,
		UploaderID:  principal.User.ID,
		Filename:    header.Filename,
		ContentType: contentType,
		Reader:      file,
	})
	switch {
	case errors.Is(err, attachments.ErrTooLarge):
		return attachmentTooLarge(c)
	case errors.Is(err, attachments.ErrUnsupportedType), errors.Is(err, attachments.ErrInvalidImage):
		return writeAPIError(c,
			fiber.StatusUnsupportedMediaType,
			"unsupported_media_type",
			"The file type is not supported.",
			map[string]any{"field": "file"},
		)
	case errors.Is(err, attachments.ErrInvalidFilename):
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The filename is invalid.",
			map[string]any{"field": "file"},
		)
	case err != nil:
		s.logger.Error("attachment upload failed",
			"request_id", requestid.FromContext(c),
			"error", err,
		)
		return writeAPIError(c,
			fiber.StatusInternalServerError,
			"internal",
			"Internal server error.",
			nil,
		)
	}
	return c.Status(fiber.StatusCreated).JSON(attachmentJSON(attachment))
}

func (s *server) downloadAttachment(c fiber.Ctx) error {
	principal := currentPrincipal(c)
	attachment, file, err := s.attachments.Open(c.Context(), c.Params("attachment_id"))
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return fiber.ErrNotFound
	case err != nil:
		s.logger.Error("attachment download failed",
			"request_id", requestid.FromContext(c),
			"attachment_id", c.Params("attachment_id"),
			"error", err,
		)
		return fiber.ErrInternalServerError
	}

	if attachment.MessageID == nil {
		if attachment.UploaderID != principal.User.ID {
			_ = file.Close()
			return fiber.ErrNotFound
		}
	} else if _, err := s.requireChannelPermission(c, attachment.ChannelID, 0); err != nil {
		_ = file.Close()
		return err
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": attachment.Filename})
	if disposition == "" {
		disposition = "attachment"
	}
	c.Set(fiber.HeaderContentType, "application/octet-stream")
	c.Set(fiber.HeaderContentDisposition, disposition)
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	return c.SendStreamWriter(func(w *bufio.Writer) {
		defer func() {
			_ = file.Close()
		}()
		if _, err := io.Copy(w, file); err != nil {
			s.logger.Warn("attachment stream failed",
				"attachment_id", attachment.ID,
				"error", err,
			)
		}
	})
}

func attachmentTooLarge(c fiber.Ctx) error {
	return writeAPIError(c,
		fiber.StatusRequestEntityTooLarge,
		"payload_too_large",
		"The file is too large.",
		map[string]any{"max_bytes": attachments.MaxBytes},
	)
}

// sniffContentType fills in a missing or generic declared type from the file
// prefix, then rewinds the reader.
func sniffContentType(file io.ReadSeeker, declared string) string {
	normalized := declared
	if mediaType, _, err := mime.ParseMediaType(declared); err == nil {
		normalized = mediaType
	}
	if normalized != "" && normalized != "application/octet-stream" {
		return declared
	}
	prefix := make([]byte, 512)
	n, _ := file.Read(prefix)
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return declared
	}
	return http.DetectContentType(prefix[:n])
}
