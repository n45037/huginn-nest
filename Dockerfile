# syntax=docker/dockerfile:1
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

FROM golang:1.27-alpine AS build

WORKDIR /src

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -X github.com/huginn/huginn-nest/internal/version.Version=${VERSION}" \
    -o /out/nest \
    ./cmd/nest

FROM alpine:3.22

ARG VERSION=dev
LABEL org.opencontainers.image.title="Huginn Nest" \
      org.opencontainers.image.description="Self-hosted, single-binary, Discord-like community server for the Huginn network." \
      org.opencontainers.image.source="https://github.com/n45037/huginn-nest" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later"

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S nest \
    && adduser -S -G nest -H -h /app nest \
    && mkdir -p /data \
    && chmod 0700 /data \
    && chown nest:nest /data

WORKDIR /app
COPY --from=build /out/nest /app/nest

USER nest

ENV HUGINN_HOST=0.0.0.0 \
    HUGINN_PORT=8080 \
    HUGINN_DATA_DIR=/data

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || exit 1

ENTRYPOINT ["/app/nest"]
CMD ["serve"]
