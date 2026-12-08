#!/bin/sh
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
