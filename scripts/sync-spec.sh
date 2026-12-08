#!/bin/sh
# Copy the pinned protocol snapshot from the sibling huginn-protocol repository.
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
protocol_repo=${PROTOCOL_REPO:-"$repo_root/../protocol"}

if [ ! -d "$protocol_repo" ]; then
    echo "sync-spec: protocol repository not found at $protocol_repo" >&2
    echo "sync-spec: set PROTOCOL_REPO to the huginn-protocol checkout" >&2
    exit 1
fi

if [ ! -f "$protocol_repo/SPEC_VERSION" ]; then
    echo "sync-spec: $protocol_repo/SPEC_VERSION is missing" >&2
    echo "sync-spec: the protocol snapshot is not published yet (protocol P01)" >&2
    exit 1
fi

sync_dir() {
    name=$1
    src="$protocol_repo/$name"
    dst="$repo_root/spec/$name"
    [ -d "$src" ] || return 0
    rm -rf "$dst"
    mkdir -p "$dst"
    cp -R "$src/." "$dst/"
    echo "sync-spec: copied $name"
}

sync_dir openapi
sync_dir asyncapi
sync_dir schemas
sync_dir fixtures

cp "$protocol_repo/SPEC_VERSION" "$repo_root/SPEC_VERSION"
echo "sync-spec: pinned $(cat "$repo_root/SPEC_VERSION")"
