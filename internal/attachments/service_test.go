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
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

type fakeMetadataStore struct {
	byID      map[string]store.Attachment
	created   []store.Attachment
	createErr error
	getErr    error
}

func (f *fakeMetadataStore) CreateAttachment(_ context.Context, attachment store.Attachment) (store.Attachment, error) {
	if f.createErr != nil {
		return store.Attachment{}, f.createErr
	}
	if f.byID == nil {
		f.byID = make(map[string]store.Attachment)
	}
	f.byID[attachment.ID] = attachment
	f.created = append(f.created, attachment)
	return attachment, nil
}

func (f *fakeMetadataStore) AttachmentByID(_ context.Context, attachmentID string) (store.Attachment, error) {
	if f.getErr != nil {
		return store.Attachment{}, f.getErr
	}
	attachment, ok := f.byID[attachmentID]
	if !ok {
		return store.Attachment{}, store.ErrNotFound
	}
	return attachment, nil
}

func pngBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func testService(t *testing.T) (*Service, *Storage, *fakeMetadataStore) {
	t.Helper()
	storage, err := NewStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	metadata := &fakeMetadataStore{}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	return NewService(metadata, storage, func() time.Time { return now }), storage, metadata
}

func TestServiceUploadImage(t *testing.T) {
	service, storage, metadata := testService(t)
	data := pngBytes(t, 3, 2)
	attachment, err := service.Upload(context.Background(), UploadInput{
		ChannelID:   "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		UploaderID:  "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Filename:    `..\evil/photo.png`,
		ContentType: "image/png; charset=binary",
		Reader:      bytes.NewReader(data),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if attachment.ID == "" || !strings.HasPrefix(attachment.ID, "att_") {
		t.Fatalf("attachment id = %q", attachment.ID)
	}
	if attachment.Filename != "photo.png" || attachment.ContentType != "image/png" {
		t.Fatalf("attachment = %+v", attachment)
	}
	if attachment.MessageID != nil || attachment.SizeBytes != int64(len(data)) {
		t.Fatalf("attachment fields = %+v", attachment)
	}
	if attachment.Width == nil || *attachment.Width != 3 || attachment.Height == nil || *attachment.Height != 2 {
		t.Fatalf("dimensions = %v x %v", attachment.Width, attachment.Height)
	}
	if len(metadata.created) != 1 {
		t.Fatalf("created rows = %d", len(metadata.created))
	}
	if _, err := storage.Open(attachment.StorageKey); err != nil {
		t.Fatalf("stored file: %v", err)
	}

	opened, file, err := service.Open(context.Background(), attachment.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		_ = file.Close()
	}()
	if opened.ID != attachment.ID {
		t.Fatalf("opened = %+v", opened)
	}
	content, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(content, data) {
		t.Fatalf("opened content = %d bytes, %v", len(content), err)
	}
}

func TestServiceRejectsUnsafeUploads(t *testing.T) {
	service, storage, metadata := testService(t)
	ctx := context.Background()
	input := UploadInput{
		ChannelID:   "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		UploaderID:  "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Filename:    "file.png",
		ContentType: "image/png",
		Reader:      bytes.NewReader(pngBytes(t, 1, 1)),
	}

	unsupported := input
	unsupported.ContentType = "text/html"
	if _, err := service.Upload(ctx, unsupported); !errors.Is(err, ErrUnsupportedType) {
		t.Fatalf("unsupported type = %v, want ErrUnsupportedType", err)
	}

	control := input
	control.Filename = "bad\x00name.png"
	if _, err := service.Upload(ctx, control); !errors.Is(err, ErrInvalidFilename) {
		t.Fatalf("control filename = %v, want ErrInvalidFilename", err)
	}

	dotdot := input
	dotdot.Filename = ".."
	if _, err := service.Upload(ctx, dotdot); !errors.Is(err, ErrInvalidFilename) {
		t.Fatalf("dotdot filename = %v, want ErrInvalidFilename", err)
	}

	invalidImage := input
	invalidImage.Reader = strings.NewReader("not an image")
	if _, err := service.Upload(ctx, invalidImage); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("invalid image = %v, want ErrInvalidImage", err)
	}
	if len(metadata.created) != 0 {
		t.Fatalf("metadata rows after failures = %d", len(metadata.created))
	}
	if entries, _ := os.ReadDir(storage.root); len(entries) != 0 {
		t.Fatalf("files left after failures = %d", len(entries))
	}
}

func TestServiceCleansUpOnStoreFailure(t *testing.T) {
	service, storage, metadata := testService(t)
	metadata.createErr = errors.New("database down")
	_, err := service.Upload(context.Background(), UploadInput{
		ChannelID:   "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		UploaderID:  "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Filename:    "doc.pdf",
		ContentType: "application/pdf",
		Reader:      strings.NewReader("pdf"),
	})
	if err == nil {
		t.Fatal("Upload accepted a store failure")
	}
	if entries, _ := os.ReadDir(storage.root); len(entries) != 0 {
		t.Fatalf("files left after store failure = %d", len(entries))
	}
}

func TestServiceNonImageHasNoDimensions(t *testing.T) {
	service, _, _ := testService(t)
	attachment, err := service.Upload(context.Background(), UploadInput{
		ChannelID:   "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		UploaderID:  "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Filename:    "notes.txt",
		ContentType: "text/plain",
		Reader:      strings.NewReader("hello"),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if attachment.Width != nil || attachment.Height != nil {
		t.Fatalf("dimensions = %v x %v, want null", attachment.Width, attachment.Height)
	}
}
