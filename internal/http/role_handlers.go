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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

var permissionTextPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)

type roleResponse struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Color       *string `json:"color"`
	Permissions string  `json:"permissions"`
	Position    int     `json:"position"`
	Hoist       bool    `json:"hoist"`
	Mentionable bool    `json:"mentionable"`
	IsDefault   bool    `json:"is_default"`
	CreatedAt   string  `json:"created_at"`
}

type rolePage struct {
	Items []roleResponse `json:"items"`
	Page  pageInfo       `json:"page"`
}

type roleCreateRequest struct {
	Name        string             `json:"name"`
	Color       nullableString     `json:"color"`
	Permissions optionalPermission `json:"permissions"`
	Position    *int               `json:"position"`
	Hoist       *bool              `json:"hoist"`
	Mentionable *bool              `json:"mentionable"`
}

type roleUpdateRequest struct {
	Name        *string            `json:"name"`
	Color       nullableString     `json:"color"`
	Permissions optionalPermission `json:"permissions"`
	Position    *int               `json:"position"`
	Hoist       *bool              `json:"hoist"`
	Mentionable *bool              `json:"mentionable"`
}

// optionalPermission distinguishes an absent permissions field from an
// explicit null or an invalid decimal string.
type optionalPermission struct {
	Set   bool
	Value uint64
}

func (o *optionalPermission) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		return errors.New("permissions must be a decimal string")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if !permissionTextPattern.MatchString(raw) {
		return fmt.Errorf("permissions %q is not an unsigned 64-bit decimal string", raw)
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return err
	}
	o.Value = value
	return nil
}

func roleJSON(role store.Role) roleResponse {
	return roleResponse{
		ID:          role.ID,
		Name:        role.Name,
		Color:       role.Color,
		Permissions: strconv.FormatUint(role.Permissions, 10),
		Position:    role.Position,
		Hoist:       role.Hoist,
		Mentionable: role.Mentionable,
		IsDefault:   role.IsDefault,
		CreatedAt:   protocol.FormatTimestamp(role.CreatedAt),
	}
}

func (s *server) listRoles(c fiber.Ctx) error {
	offset, limit, ok := pageParams(c, "roles")
	if !ok {
		return nil
	}
	roles, total, err := s.roles.List(c.Context(), offset, limit)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	items := make([]roleResponse, 0, len(roles))
	for _, role := range roles {
		items = append(items, roleJSON(role))
	}
	return c.JSON(rolePage{
		Items: items,
		Page:  buildPage(offset, limit, total, "roles"),
	})
}

func (s *server) createRole(c fiber.Ctx) error {
	actor, err := s.roleActor(c)
	if err != nil {
		return s.writeRoleInternal(c, err)
	}
	var request roleCreateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}
	input := domain.CreateRoleInput{
		Name:        request.Name,
		Color:       request.Color.Value,
		Position:    request.Position,
		Hoist:       request.Hoist,
		Mentionable: request.Mentionable,
	}
	if request.Permissions.Set {
		value := request.Permissions.Value
		input.Permissions = &value
	}
	role, err := s.roles.Create(c.Context(), actor, input)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	s.publishRoleEvent("role.create", roleJSON(role))
	return c.Status(fiber.StatusCreated).JSON(roleJSON(role))
}

func (s *server) getRole(c fiber.Ctx) error {
	role, err := s.roles.Get(c.Context(), c.Params("role_id"))
	if err != nil {
		return s.writeDomainError(c, err)
	}
	return c.JSON(roleJSON(role))
}

func (s *server) updateRole(c fiber.Ctx) error {
	actor, err := s.roleActor(c)
	if err != nil {
		return s.writeRoleInternal(c, err)
	}
	var request roleUpdateRequest
	if err := c.Bind().Body(&request); err != nil {
		return writeAPIError(c,
			fiber.StatusBadRequest,
			"invalid_request",
			"The request body is invalid.",
			nil,
		)
	}
	input := domain.UpdateRoleInput{
		Name:        request.Name,
		ColorSet:    request.Color.Set,
		Color:       request.Color.Value,
		Position:    request.Position,
		Hoist:       request.Hoist,
		Mentionable: request.Mentionable,
	}
	if request.Permissions.Set {
		value := request.Permissions.Value
		input.Permissions = &value
	}
	role, err := s.roles.Update(c.Context(), actor, c.Params("role_id"), input)
	if err != nil {
		return s.writeDomainError(c, err)
	}
	s.publishRoleEvent("role.update", roleJSON(role))
	return c.JSON(roleJSON(role))
}

func (s *server) deleteRole(c fiber.Ctx) error {
	actor, err := s.roleActor(c)
	if err != nil {
		return s.writeRoleInternal(c, err)
	}
	roleID := c.Params("role_id")
	if err := s.roles.Delete(c.Context(), actor, roleID); err != nil {
		return s.writeDomainError(c, err)
	}
	s.publishRoleEvent("role.delete", map[string]string{"role_id": roleID})
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *server) roleActor(c fiber.Ctx) (domain.RoleActor, error) {
	principal := currentPrincipal(c)
	if s.permissions == nil {
		stub := permissions.ForUser(principal.User.IsOwner)
		highest := 0
		if principal.User.IsOwner {
			highest = math.MaxInt
		}
		return domain.RoleActor{
			UserID:          principal.User.ID,
			CanManageRoles:  stub.Has(permissions.ManageRoles),
			IsOwner:         principal.User.IsOwner,
			IsAdministrator: principal.User.IsOwner,
			HighestPosition: highest,
		}, nil
	}

	authority, err := s.permissions.Authority(c.Context(), principal.User.ID, principal.User.IsOwner)
	if err != nil {
		return domain.RoleActor{}, err
	}
	canManage, err := s.permissions.Has(c.Context(), principal.User.ID, principal.User.IsOwner, "", permissions.ManageRoles)
	if err != nil {
		return domain.RoleActor{}, err
	}
	return domain.RoleActor{
		UserID:          principal.User.ID,
		CanManageRoles:  canManage,
		IsOwner:         authority.IsOwner,
		IsAdministrator: authority.IsAdministrator,
		HighestPosition: authority.HighestPosition,
	}, nil
}

func (s *server) publishRoleEvent(event string, payload any) {
	if s.permissions != nil {
		s.permissions.Invalidate()
	}
	s.publishGateway(event, payload)
}

func (s *server) writeRoleInternal(c fiber.Ctx, err error) error {
	s.logger.Error("role request failed",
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
