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

package lua

import (
	"context"
	"errors"
	"sort"
)

// Validation is the result of compiling a candidate script.
type Validation struct {
	Hooks    []string
	Commands []string
	Logs     []LogLine
}

// ValidateSourceScript compiles a script and discovers its hooks and commands
// without persisting anything or sending messages. The operator CLI uses it
// before storing a new script.
func ValidateSourceScript(ctx context.Context, cfg Config, executor Executor, name, source string, capabilities []string) (Validation, error) {
	if err := ValidateName(name); err != nil {
		return Validation{}, err
	}
	if err := ValidateSource(source); err != nil {
		return Validation{}, err
	}
	normalized, err := NormalizeCapabilities(capabilities)
	if err != nil {
		return Validation{}, err
	}
	if !cfg.Enabled {
		cfg = DefaultConfig()
		cfg.Enabled = true
	}
	handler := &validationHandler{}
	result, runErr := executor.Run(ctx, cfg, RunRequest{
		Script: Script{
			ID:           "scr_validation",
			Name:         name,
			Source:       source,
			Capabilities: normalized,
		},
		Storage: map[string]string{},
		DryRun:  true,
		Handler: handler,
	})
	commands := append([]string(nil), handler.commands...)
	sort.Strings(commands)
	validation := Validation{
		Hooks:    append([]string(nil), result.Hooks...),
		Commands: commands,
		Logs:     append([]LogLine(nil), result.Logs...),
	}
	if runErr != nil {
		return validation, runErr
	}
	return validation, nil
}

type validationHandler struct {
	commands []string
}

func (h *validationHandler) SendMessage(context.Context, string, string, string, *string) (string, error) {
	return "", errors.New("messages are unavailable during validation")
}

func (h *validationHandler) GetMember(context.Context, string, string) (any, error) {
	return nil, nil
}

func (h *validationHandler) SetStorage(context.Context, string, string, string) error {
	return nil
}

func (h *validationHandler) RegisterCommand(_ context.Context, _ string, name, _ string) error {
	for _, existing := range h.commands {
		if existing == name {
			return nil
		}
	}
	h.commands = append(h.commands, name)
	return nil
}
