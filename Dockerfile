# syntax=docker/dockerfile:1.7
# Odea — Production Go server container image (odea-server + UI assets + signed Go host binaries).
# Supports linux/amd64 and linux/arm64.

ARG GO_IMAGE=golang:1.27-bookworm
ARG RUNTIME_IMAGE=debian:bookworm-slim
ARG ODEA_VERSION=0.4.0
ARG WITH_PREVIEWS=1

# Stage 1: cross-compile the 6 zero-CGO Go host connector binaries.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS connector-builder
ARG ODEA_VERSION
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
        -ldflags "-s -w -X agora/connector/internal/version.Version=${ODEA_VERSION}" \
        -o "/out/odea-${os}-${arch}${ext}" ./cmd/odea; \
    done

# Stage 2: compile the Go server binary (SQL migrations are embedded via server/db/migrations).
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS server-builder
ARG TARGETOS
ARG TARGETARCH
ARG ODEA_VERSION
WORKDIR /src
COPY shared/go.mod ./shared/
COPY server/go.mod server/go.sum ./server/
WORKDIR /src/server
RUN go mod download
COPY shared/ /src/shared/
COPY server/ ./
RUN CGO_ENABLED=0 GOOS="${TARGETOS:-linux}" GOARCH="${TARGETARCH:-amd64}" \
    go build -trimpath \
      -ldflags "-s -w -X main.ServerVersion=${ODEA_VERSION}" \
      -o /out/odea-server ./cmd/odea-server

# Stage 3: lean non-root runtime image.
FROM ${RUNTIME_IMAGE} AS runtime
ARG ODEA_VERSION
ARG WITH_PREVIEWS
ARG UID=1000
ARG GID=1000

ENV ODEA_VERSION=${ODEA_VERSION} \
    ODEA_MODE=all \
    ODEA_PROFILE=solo \
    ODEA_LISTEN_ADDR=0.0.0.0:7820 \
    ODEA_DATA=/data \
    ODEA_STATIC_DIR=/app/static \
    ODEA_BINARIES_DIR=/data/poste \
    ODEA_AUTO_MIGRATE=true \
    ODEA_S3_BUCKET=agora-attachments \
    ODEA_S3_REGION=us-east-1 \
    ODEA_S3_USE_SSL=false \
    ODEA_SHUTDOWN_TIMEOUT=10s

RUN set -eu; \
    apt-get update; \
    PKGS="ca-certificates curl openssl python3"; \
    if [ "${WITH_PREVIEWS}" = "1" ]; then \
      PKGS="${PKGS} poppler-utils ffmpeg"; \
    fi; \
    apt-get install -y --no-install-recommends ${PKGS}; \
    rm -rf /var/lib/apt/lists/*; \
    groupadd -g "${GID}" odea; \
    useradd -u "${UID}" -g "${GID}" -m -s /bin/sh odea

WORKDIR /app

COPY --from=server-builder /out/odea-server /usr/local/bin/odea-server
COPY server/db/migrations /app/migrations
COPY web /app/static
COPY connector/grammaire.json /app/connector/grammaire.json
COPY tools/odea-publier /app/tools/odea-publier
COPY deploy/docker-entrypoint-go.sh /usr/local/bin/docker-entrypoint-go.sh
COPY --from=connector-builder /out /opt/odea/poste-dist

RUN chmod +x /usr/local/bin/docker-entrypoint-go.sh /app/tools/odea-publier && \
    mkdir -p /data && \
    chown -R odea:odea /data /app /opt/odea/poste-dist

USER odea
VOLUME ["/data"]
EXPOSE 7820

HEALTHCHECK --interval=15s --timeout=5s --start-period=15s --retries=5 \
  CMD curl -fsS http://127.0.0.1:7820/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint-go.sh"]
