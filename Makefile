SHELL := /bin/sh

GO ?= go
BINARY := bin/nest
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GOLANGCI_LINT_VERSION ?= v2.15.0
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo "$$($(GO) env GOPATH)/bin/golangci-lint")
LDFLAGS := -X github.com/huginn/huginn-nest/internal/version.Version=$(VERSION)

.PHONY: all dev build test lint check sync-spec tools clean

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

tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

clean:
	rm -rf bin coverage.out
