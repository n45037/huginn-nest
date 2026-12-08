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
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/store"
)

func pngBytesHTTP(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func addFilePart(t *testing.T, writer *multipart.Writer, filename, contentType string, data []byte) {
	t.Helper()
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write part: %v", err)
	}
}

func uploadMultipart(t *testing.T, app *fiber.App, path, token string, build func(*multipart.Writer)) *http.Response {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	build(writer)
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("upload request: %v", err)
	}
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})
	return resp
}

func TestAttachmentUploadAndDownloadHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)

	data := pngBytesHTTP(t, 4, 3)
	resp := uploadMultipart(t, env.app, "/api/v1/channels/"+channelID+"/attachments", owner.AccessToken, func(writer *multipart.Writer) {
		addFilePart(t, writer, "../photo.png", "application/octet-stream", data)
	})
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	attachment := decodeBody[attachmentResponse](t, resp)
	if !strings.HasPrefix(attachment.ID, "att_") || attachment.MessageID != nil {
		t.Fatalf("attachment = %+v", attachment)
	}
	if attachment.Filename != "photo.png" || attachment.ContentType != "image/png" {
		t.Fatalf("attachment metadata = %+v", attachment)
	}
	if attachment.Width == nil || *attachment.Width != 4 || attachment.Height == nil || *attachment.Height != 3 {
		t.Fatalf("dimensions = %v x %v", attachment.Width, attachment.Height)
	}
	if attachment.SizeBytes != int64(len(data)) || attachment.URL != "/api/v1/attachments/"+attachment.ID {
		t.Fatalf("attachment size/url = %+v", attachment)
	}

	download := func(token string) *http.Response {
		return requestJSON(t, env.app, "GET", attachment.URL, nil, token)
	}
	resp = download(owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("download status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("download content-type = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("download cache-control = %q", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("download nosniff = %q", got)
	}
	if got := resp.Header.Get("Content-Disposition"); !strings.Contains(got, "attachment") || !strings.Contains(got, "photo.png") {
		t.Fatalf("download disposition = %q", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(body, data) {
		t.Fatalf("download body = %d bytes, %v", len(body), err)
	}

	if resp = download(""); resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("unauthenticated download status = %d", resp.StatusCode)
	}
	if resp = download(member.AccessToken); resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("other uploader download status = %d", resp.StatusCode)
	}

	resp = uploadMultipart(t, env.app, "/api/v1/channels/"+channelID+"/attachments", owner.AccessToken, func(writer *multipart.Writer) {
		addFilePart(t, writer, "notes.txt", "text/plain", []byte("hello"))
	})
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("text upload status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	textAttachment := decodeBody[attachmentResponse](t, resp)
	if textAttachment.ContentType != "text/plain" || textAttachment.Width != nil || textAttachment.Height != nil {
		t.Fatalf("text attachment = %+v", textAttachment)
	}
}

func TestMessageAttachmentsHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)

	upload := func(token string) attachmentResponse {
		t.Helper()
		resp := uploadMultipart(t, env.app, "/api/v1/channels/"+channelID+"/attachments", token, func(writer *multipart.Writer) {
			addFilePart(t, writer, "photo.png", "application/octet-stream", pngBytesHTTP(t, 2, 2))
		})
		if resp.StatusCode != fiber.StatusCreated {
			t.Fatalf("upload status = %d, body = %s", resp.StatusCode, readAll(t, resp))
		}
		return decodeBody[attachmentResponse](t, resp)
	}
	attachment := upload(owner.AccessToken)

	body := map[string]any{
		"content":        "",
		"nonce":          "nonce-attach-http-0001",
		"attachment_ids": []string{attachment.ID},
	}
	resp := sendMessageHTTP(t, env, owner.AccessToken, channelID, body)
	message := decodeMessage(t, resp, fiber.StatusCreated)
	if len(message.Attachments) != 1 || message.Attachments[0].ID != attachment.ID {
		t.Fatalf("message attachments = %+v", message.Attachments)
	}
	if message.Attachments[0].MessageID == nil || *message.Attachments[0].MessageID != message.ID {
		t.Fatalf("attachment message_id = %+v", message.Attachments[0].MessageID)
	}
	if message.Attachments[0].URL != "/api/v1/attachments/"+attachment.ID {
		t.Fatalf("attachment url = %q", message.Attachments[0].URL)
	}

	resp = requestJSON(t, env.app, "GET", "/api/v1/channels/"+channelID+"/messages", nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	page := decodeBody[messagePage](t, resp)
	if len(page.Items) != 1 || len(page.Items[0].Attachments) != 1 {
		t.Fatalf("listed messages = %+v", page.Items)
	}

	download := func(token string) *http.Response {
		return requestJSON(t, env.app, "GET", attachment.URL, nil, token)
	}
	if resp = download(owner.AccessToken); resp.StatusCode != fiber.StatusOK {
		t.Fatalf("owner attached download = %d", resp.StatusCode)
	}
	if resp = download(member.AccessToken); resp.StatusCode != fiber.StatusOK {
		t.Fatalf("member attached download = %d", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+store.DefaultRoleID, map[string]any{
		"permissions": "2",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("hide default view status = %d", resp.StatusCode)
	}
	if resp = download(member.AccessToken); resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden attached download = %d, want 404", resp.StatusCode)
	}
	resp = requestJSON(t, env.app, "PATCH", "/api/v1/nest/roles/"+store.DefaultRoleID, map[string]any{
		"permissions": "3",
	}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("restore default view status = %d", resp.StatusCode)
	}

	resp = sendMessageHTTP(t, env, owner.AccessToken, channelID, body)
	replayed := decodeMessage(t, resp, fiber.StatusOK)
	if replayed.ID != message.ID {
		t.Fatalf("replay id = %s, want %s", replayed.ID, message.ID)
	}

	other := upload(owner.AccessToken)
	conflictBody := map[string]any{
		"content":        "",
		"nonce":          "nonce-attach-http-0001",
		"attachment_ids": []string{other.ID},
	}
	resp = sendMessageHTTP(t, env, owner.AccessToken, channelID, conflictBody)
	if resp.StatusCode != fiber.StatusConflict {
		t.Fatalf("conflicting replay status = %d, want 409", resp.StatusCode)
	}

	memberUpload := upload(member.AccessToken)
	foreignBody := map[string]any{
		"content":        "foreign",
		"nonce":          "nonce-attach-http-0002",
		"attachment_ids": []string{memberUpload.ID},
	}
	resp = sendMessageHTTP(t, env, owner.AccessToken, channelID, foreignBody)
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("foreign attachment status = %d, want 400", resp.StatusCode)
	}

	resp = requestJSON(t, env.app, "DELETE", "/api/v1/channels/"+channelID+"/messages/"+message.ID, nil, owner.AccessToken)
	if resp.StatusCode != fiber.StatusNoContent {
		t.Fatalf("delete message status = %d", resp.StatusCode)
	}
	if resp = download(owner.AccessToken); resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("deleted attachment download = %d, want 404", resp.StatusCode)
	}
	due, err := env.store.DueFileDeletions(context.Background(), time.Now().UTC().Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("DueFileDeletions: %v", err)
	}
	if len(due) != 1 {
		t.Fatalf("queued deletions = %d, want 1", len(due))
	}
}

func TestAttachmentUploadValidationHTTP(t *testing.T) {
	env := newAuthTestEnv(t, true)
	owner := env.register(t, "owner")
	_, member := registerAs(t, env, "member")
	channelID := newMessageChannelHTTP(t, env, owner.AccessToken)
	path := "/api/v1/channels/" + channelID + "/attachments"

	resp := requestJSON(t, env.app, "POST", path, map[string]any{"file": "x"}, owner.AccessToken)
	if resp.StatusCode != fiber.StatusUnsupportedMediaType {
		t.Fatalf("json upload status = %d, want 415", resp.StatusCode)
	}

	resp = uploadMultipart(t, env.app, path, owner.AccessToken, func(writer *multipart.Writer) {
		_ = writer.WriteField("note", "no file")
	})
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("missing file status = %d, want 400", resp.StatusCode)
	}

	resp = uploadMultipart(t, env.app, path, owner.AccessToken, func(writer *multipart.Writer) {
		addFilePart(t, writer, "one.txt", "text/plain", []byte("one"))
		addFilePart(t, writer, "two.txt", "text/plain", []byte("two"))
	})
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("two files status = %d, want 400", resp.StatusCode)
	}

	resp = uploadMultipart(t, env.app, path, owner.AccessToken, func(writer *multipart.Writer) {
		addFilePart(t, writer, "page.html", "text/html", []byte("<html></html>"))
	})
	if resp.StatusCode != fiber.StatusUnsupportedMediaType {
		t.Fatalf("html upload status = %d, want 415", resp.StatusCode)
	}

	resp = uploadMultipart(t, env.app, path, owner.AccessToken, func(writer *multipart.Writer) {
		addFilePart(t, writer, "../../etc/passwd", "text/plain", []byte("safe"))
	})
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("traversal upload status = %d, body = %s", resp.StatusCode, readAll(t, resp))
	}
	if got := decodeBody[attachmentResponse](t, resp); got.Filename != "passwd" {
		t.Fatalf("sanitized filename = %q, want passwd", got.Filename)
	}

	// A member without VIEW_CHANNEL sees the channel as absent.
	hiddenRole := createRoleHTTP(t, env, owner.AccessToken, map[string]any{
		"name":        "NoView",
		"permissions": "0",
		"position":    10,
	})
	if err := env.store.AddMemberRole(context.Background(), member.User.ID, hiddenRole.ID); err != nil {
		t.Fatalf("AddMemberRole: %v", err)
	}
	if err := env.store.SetChannelRoleOverwrite(context.Background(), channelID, hiddenRole.ID,
		0, uint64(permissions.ViewChannel)); err != nil {
		t.Fatalf("SetChannelRoleOverwrite: %v", err)
	}
	resp = uploadMultipart(t, env.app, path, member.AccessToken, func(writer *multipart.Writer) {
		addFilePart(t, writer, "hidden.txt", "text/plain", []byte("hidden"))
	})
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("hidden upload status = %d, want 404", resp.StatusCode)
	}
}
