# Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
# Copyright (C) 2026 Artemii Fedotov (n45037)
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU Affero General Public License as published
# by the Free Software Foundation, either version 3 of the License, or
# (at your option) any later version.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU Affero General Public License for more details.
#
# You should have received a copy of the GNU Affero General Public License
# along with this program.  If not, see <https://www.gnu.org/licenses/>.

SHELL := /bin/sh

GO ?= go
BINARY := bin/nest
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
PROTOCOL_REPO ?= ../protocol
export PROTOCOL_REPO
GOLANGCI_LINT_VERSION ?= v2.15.0
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo "$$($(GO) env GOPATH)/bin/golangci-lint")
LDFLAGS := -X github.com/huginn/huginn-nest/internal/version.Version=$(VERSION)

.PHONY: all dev build test lint check sync-spec spec-check tools release-snapshot clean

all: check

dev:
	$(GO) run ./cmd/nest serve

build:
	@mkdir -p $(dir $(BINARY))
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/nest

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...
	@test -x "$(GOLANGCI_LINT)" || { echo "golangci-lint not found; run make tools" >&2; exit 1; }
	"$(GOLANGCI_LINT)" run

check: lint test build

sync-spec:
	./scripts/sync-spec.sh

spec-check:
	@test -f "$(PROTOCOL_REPO)/scripts/contract-check.mjs" || { echo "protocol checkout not found at $(PROTOCOL_REPO); set PROTOCOL_REPO or skip this optional check" >&2; exit 1; }
	node "$(PROTOCOL_REPO)/scripts/contract-check.mjs" --spec ./spec

tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

release-snapshot:
	@command -v goreleaser >/dev/null 2>&1 || { echo "goreleaser not found; install GoReleaser v2 to build a snapshot" >&2; exit 1; }
	goreleaser release --snapshot --clean

clean:
	rm -rf bin coverage.out
