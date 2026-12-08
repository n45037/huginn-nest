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

// Package version holds API, gateway, and build version metadata.
package version

// Version is the nest software version. Builds override it with
// -ldflags "-X github.com/huginn/huginn-nest/internal/version.Version=...".
var Version = "dev"

const (
	// SpecVersion is the pinned huginn-protocol version implemented by this
	// build. It must match SPEC_VERSION at the repository root.
	SpecVersion = "1.0.0-rc.1"
	// APIVersion is the REST API version served under /api/.
	APIVersion = "v1"
	// GatewayVersion is the WebSocket gateway version. The protocol uses bare
	// numeric versions in gateway.versions, while the gateway path is /gateway/v1.
	GatewayVersion = "1"
)
