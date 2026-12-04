# syntax=docker/dockerfile:1.7
# Agora — Multi-arch container image (server + prebuilt Go host binaries).
# Supports linux/amd64 and linux/arm64.

ARG GO_IMAGE=golang:1.27-bookworm
ARG PYTHON_IMAGE=python:3.12-slim-bookworm
ARG AGORA_VERSION=1.0.0
ARG WITH_PREVIEWS=1

# Stage 1: cross-compile the 6 Go host connector binaries (zero CGO).
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS poste-builder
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

# Stage 2: lean non-root Python 3.12 runtime.
FROM ${PYTHON_IMAGE} AS runtime
ARG AGORA_VERSION
ARG WITH_PREVIEWS
ARG UID=1000
ARG GID=1000

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    MALLOC_ARENA_MAX=2 \
    AGORA_VERSION=${AGORA_VERSION} \
    AGORA_CONFIG=/data/agora.yaml \
    AGORA_DATA=/data

RUN set -eu; \
    apt-get update; \
    PKGS="openssl ca-certificates"; \
    if [ "${WITH_PREVIEWS}" = "1" ]; then \
      PKGS="${PKGS} poppler-utils ffmpeg"; \
    fi; \
    apt-get install -y --no-install-recommends ${PKGS}; \
    rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY requirements.txt ./
RUN pip install --no-cache-dir --disable-pip-version-check -r requirements.txt

COPY sentinel_agora/ ./sentinel_agora/
# The server reads the command grammar of the client at startup.
COPY connector/grammaire.json ./connector/grammaire.json
COPY agora.example.yaml ./agora.example.yaml
COPY tools/agora-publier ./tools/agora-publier
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY --from=poste-builder /out /opt/agora/poste-dist

RUN chmod +x /usr/local/bin/docker-entrypoint.sh /app/tools/agora-publier && \
    groupadd -g "${GID}" agora && \
    useradd -u "${UID}" -g "${GID}" -m -s /bin/sh agora && \
    mkdir -p /data && chown -R agora:agora /data /app

USER agora
VOLUME ["/data"]
EXPOSE 7820

HEALTHCHECK --interval=15s --timeout=5s --start-period=20s --retries=5 \
  CMD python3 -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:7820/v2/health', timeout=3)" || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
