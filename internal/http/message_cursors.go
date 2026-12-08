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
	"encoding/base64"
	"encoding/json"
)

type messageCursorPayload struct {
	ChannelID string `json:"c"`
	MessageID string `json:"m"`
}

func encodeMessageCursor(channelID, messageID string) string {
	raw, _ := json.Marshal(messageCursorPayload{ChannelID: channelID, MessageID: messageID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeMessageCursor(raw, channelID string) (string, bool) {
	if raw == "" || len(raw) > maxCursorLength {
		return "", false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", false
	}
	var payload messageCursorPayload
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return "", false
	}
	if payload.ChannelID != channelID || payload.MessageID == "" {
		return "", false
	}
	return payload.MessageID, true
}
