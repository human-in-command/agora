# syntax=docker/dockerfile:1.7
# Multi-stage build for the Agora Go server (agora-server).
# Build from repository root:
#   docker build -f server/Dockerfile -t agora-server:local .

ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.21
ARG AGORA_VERSION=dev

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG AGORA_VERSION

WORKDIR /src

# Copy workspace and module manifests first for layer caching.
COPY go.work ./
COPY connector/go.mod connector/go.sum ./connector/
COPY shared/go.mod ./shared/
COPY server/go.mod server/go.sum ./server/

RUN cd server && go mod download

# Copy Go source trees required by the server module.
COPY shared/ ./shared/
COPY server/ ./server/

RUN cd server && \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -trimpath \
      -ldflags "-s -w -X main.ServerVersion=${AGORA_VERSION}" \
      -o /out/agora-server ./cmd/agora-server

FROM ${RUNTIME_IMAGE} AS runtime
ARG UID=1000
ARG GID=1000

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g "${GID}" agora && \
    adduser -u "${UID}" -G agora -D -s /sbin/nologin agora

COPY --from=builder /out/agora-server /usr/local/bin/agora-server
COPY --chown=agora:agora sentinel_agora/v2/static/ /app/static/

ENV AGORA_LISTEN_ADDR=0.0.0.0:8080 \
    AGORA_STATIC_DIR=/app/static

USER agora
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/agora-server"]
