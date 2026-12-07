# syntax=docker/dockerfile:1.7
# Agora — Production Go server container image (agora-server + UI assets + signed Go host binaries).
# Supports linux/amd64 and linux/arm64.

ARG GO_IMAGE=golang:1.27-bookworm
ARG RUNTIME_IMAGE=debian:bookworm-slim
ARG AGORA_VERSION=0.2.0
ARG WITH_PREVIEWS=1

# Stage 1: cross-compile the 6 zero-CGO Go host connector binaries.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS connector-builder
ARG AGORA_VERSION
WORKDIR /src
COPY shared/go.mod ./shared/
COPY connector/go.mod connector/go.sum ./connector/
WORKDIR /src/connector
RUN go mod download
COPY shared/ /src/shared/
COPY connector/ ./
RUN set -eu; \
    mkdir -p /out; \
    for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do \
      os="${target%/*}"; arch="${target#*/}"; ext=""; \
      [ "$os" = "windows" ] && ext=".exe"; \
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w -X agora/connector/internal/version.Version=${AGORA_VERSION}" \
        -o "/out/agora-${os}-${arch}${ext}" ./cmd/agora; \
    done

# Stage 2: compile the Go server binary (SQL migrations are embedded via server/db/migrations).
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS server-builder
ARG TARGETOS
ARG TARGETARCH
ARG AGORA_VERSION
WORKDIR /src
COPY shared/go.mod ./shared/
COPY server/go.mod server/go.sum ./server/
WORKDIR /src/server
RUN go mod download
COPY shared/ /src/shared/
COPY server/ ./
RUN CGO_ENABLED=0 GOOS="${TARGETOS:-linux}" GOARCH="${TARGETARCH:-amd64}" \
    go build -trimpath \
      -ldflags "-s -w -X main.ServerVersion=${AGORA_VERSION}" \
      -o /out/agora-server ./cmd/agora-server

# Stage 3: lean non-root runtime image.
FROM ${RUNTIME_IMAGE} AS runtime
ARG AGORA_VERSION
ARG WITH_PREVIEWS
ARG UID=1000
ARG GID=1000

ENV AGORA_VERSION=${AGORA_VERSION} \
    AGORA_MODE=all \
    AGORA_PROFILE=solo \
    AGORA_LISTEN_ADDR=0.0.0.0:7820 \
    AGORA_DATA=/data \
    AGORA_STATIC_DIR=/app/static \
    AGORA_BINARIES_DIR=/data/poste \
    AGORA_AUTO_MIGRATE=true \
    AGORA_S3_BUCKET=agora-attachments \
    AGORA_S3_REGION=us-east-1 \
    AGORA_S3_USE_SSL=false \
    AGORA_SHUTDOWN_TIMEOUT=10s

RUN set -eu; \
    apt-get update; \
    PKGS="ca-certificates curl openssl python3"; \
    if [ "${WITH_PREVIEWS}" = "1" ]; then \
      PKGS="${PKGS} poppler-utils ffmpeg"; \
    fi; \
    apt-get install -y --no-install-recommends ${PKGS}; \
    rm -rf /var/lib/apt/lists/*; \
    groupadd -g "${GID}" agora; \
    useradd -u "${UID}" -g "${GID}" -m -s /bin/sh agora

WORKDIR /app

COPY --from=server-builder /out/agora-server /usr/local/bin/agora-server
COPY server/db/migrations /app/migrations
COPY sentinel_agora/v2/static /app/static
COPY sentinel_agora/v2/domain/installation.py /app/sentinel_agora/v2/domain/installation.py
COPY connector/grammaire.json /app/connector/grammaire.json
COPY tools/agora-publier /app/tools/agora-publier
COPY docker-entrypoint-go.sh /usr/local/bin/docker-entrypoint-go.sh
COPY --from=connector-builder /out /opt/agora/poste-dist

RUN chmod +x /usr/local/bin/docker-entrypoint-go.sh /app/tools/agora-publier && \
    mkdir -p /data /app/sentinel_agora/v2/domain && \
    touch /app/sentinel_agora/__init__.py /app/sentinel_agora/v2/__init__.py /app/sentinel_agora/v2/domain/__init__.py && \
    chown -R agora:agora /data /app /opt/agora/poste-dist

USER agora
VOLUME ["/data"]
EXPOSE 7820

HEALTHCHECK --interval=15s --timeout=5s --start-period=15s --retries=5 \
  CMD curl -fsS http://127.0.0.1:7820/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint-go.sh"]
