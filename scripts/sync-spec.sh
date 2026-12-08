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

# Vendor the complete pinned protocol snapshot from the sibling huginn-protocol
# repository. The snapshot includes docs, fixtures, schemas, and manifest.json;
# copying only the contract directories is not a valid adoption.
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
protocol_repo=${PROTOCOL_REPO:-"$repo_root/../protocol"}
snapshot=${PROTOCOL_SNAPSHOT:-"$protocol_repo/dist/spec-snapshot"}

if [ ! -d "$protocol_repo" ]; then
    echo "sync-spec: protocol repository not found at $protocol_repo" >&2
    echo "sync-spec: set PROTOCOL_REPO to the huginn-protocol checkout" >&2
    exit 1
fi

if [ ! -f "$snapshot/SPEC_VERSION" ] || [ ! -f "$snapshot/manifest.json" ]; then
    echo "sync-spec: no built snapshot at $snapshot" >&2
    echo "sync-spec: run 'make snapshot' in $protocol_repo, then retry" >&2
    echo "sync-spec: or set PROTOCOL_SNAPSHOT to a built snapshot directory" >&2
    exit 1
fi

version=$(cat "$snapshot/SPEC_VERSION")
if [ -z "$version" ] || [ "$version" = "unreleased" ]; then
    echo "sync-spec: snapshot SPEC_VERSION is missing or unreleased" >&2
    exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
    manifest_sha=$(sha256sum "$snapshot/manifest.json" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
    manifest_sha=$(shasum -a 256 "$snapshot/manifest.json" | awk '{print $1}')
else
    echo "sync-spec: sha256sum or shasum is required" >&2
    exit 1
fi

tag=${PROTOCOL_TAG:-}
if [ -z "$tag" ] && command -v git >/dev/null 2>&1; then
    tag=$(git -C "$protocol_repo" describe --tags --exact-match HEAD 2>/dev/null || true)
fi
if [ -z "$tag" ]; then
    tag="unknown"
fi

commit=${PROTOCOL_COMMIT:-}
if [ -z "$commit" ] && command -v git >/dev/null 2>&1; then
    commit=$(git -C "$protocol_repo" rev-parse HEAD 2>/dev/null || true)
fi
if [ -z "$commit" ]; then
    commit="unknown"
fi

rm -rf "$repo_root/spec"
mkdir -p "$repo_root/spec"
cp -R "$snapshot/." "$repo_root/spec/"
cp "$snapshot/SPEC_VERSION" "$repo_root/SPEC_VERSION"

cat > "$repo_root/SPEC_SOURCE" <<EOF
spec_version: $version
source_repository: huginn-protocol
source_tag: $tag
source_commit: $commit
manifest_sha256: $manifest_sha
EOF

echo "sync-spec: vendored huginn-protocol $version ($tag)"
echo "sync-spec: manifest sha256 $manifest_sha"
