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
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

type memberResponse struct {
	User         userSummaryResponse `json:"user"`
	Nickname     *string             `json:"nickname"`
	JoinedAt     string              `json:"joined_at"`
	Roles        []string            `json:"roles"`
	TimeoutUntil *string             `json:"timeout_until"`
	IsOwner      bool                `json:"is_owner"`
}

type memberPage struct {
	Items []memberResponse `json:"items"`
	Page  pageInfo         `json:"page"`
}

type memberUpdateRequest struct {
	Nickname nullableString `json:"nickname"`
}

func memberJSON(member store.Member) memberResponse {
	roles := member.Roles
	if roles == nil {
		roles = []string{}
	}
	response := memberResponse{
		User: userSummaryResponse{
			ID:          member.ID,
			DisplayName: member.DisplayName,
			AvatarURL:   member.AvatarURL,
			CreatedAt:   protocol.FormatTimestamp(member.CreatedAt),
		},
		Nickname: member.Nickname,
		JoinedAt: protocol.FormatTimestamp(member.CreatedAt),
		Roles:    roles,
		IsOwner:  member.IsOwner,
	}
	if member.TimeoutUntil != nil {
		value := protocol.FormatTimestamp(*member.TimeoutUntil)
		response.TimeoutUntil = &value
	}
	return response
}

// MemberPayload returns the REST and gateway Member representation. Keeping one
// helper prevents the two surfaces from drifting.
func MemberPayload(member store.Member) any {
	return memberJSON(member)
}

func (s *server) publishMemberEvent(c fiber.Ctx, event, userID string) {
	if s.gateway == nil || s.members == nil {
		return
	}
	member, err := s.members.Get(c.Context(), userID)
	if err != nil {
		s.logger.Warn("member event load failed",
			"request_id", requestid.FromContext(c),
			"event", event,
			"user_id", userID,
			"error", err,
		)
		return
	}
	if err := s.gateway.Publish(event, memberJSON(member)); err != nil {
		s.logger.Warn("member event publish failed",
			"request_id", requestid.FromContext(c),
			"event", event,
			"user_id", userID,
			"error", err,
		)
	}
	if event == "member.add" {
		s.notifyLuaMember(member)
	}
}

func (s *server) listMembers(c fiber.Ctx) error {
	offset, limit, ok := pageParams(c, "members")
	if !ok {
		return nil
	}
	members, total, err := s.members.List(c.Context(), offset, limit)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	items := make([]memberResponse, 0, len(members))
	for _, member := range members {
		items = append(items, memberJSON(member))
	}
	return c.JSON(memberPage{
		Items: items,
		Page:  buildPage(offset, limit, total, "members"),
	})
}

func (s *server) getMember(c fiber.Ctx) error {
	member, err := s.members.Get(c.Context(), c.Params("user_id"))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(memberJSON(member))
}

func (s *server) updateMember(c fiber.Ctx) error {
	targetID := c.Params("user_id")
	if targetID != currentPrincipal(c).User.ID {
		if err := s.requirePermission(c, permissions.ManageRoles); err != nil {
			return err
		}
	}

	var request memberUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}
	if !request.Nickname.Set {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			map[string]any{"field": "nickname", "reason": "is required"},
		)
	}

	member, err := s.members.UpdateNickname(c.Context(), targetID, request.Nickname.Value)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	s.publishMemberEvent(c, "member.update", member.ID)
	return c.JSON(memberJSON(member))
}
