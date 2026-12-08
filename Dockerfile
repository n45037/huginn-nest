# syntax=docker/dockerfile:1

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
