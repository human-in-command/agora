# syntax=docker/dockerfile:1.7
# Multi-stage build for the Odea Go server (odea-server).
# Build from repository root:
#   docker build -f server/Dockerfile -t odea-server:local .

ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.21
ARG ODEA_VERSION=dev

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG ODEA_VERSION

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
      -ldflags "-s -w -X main.ServerVersion=${ODEA_VERSION}" \
      -o /out/odea-server ./cmd/odea-server

FROM ${RUNTIME_IMAGE} AS runtime
ARG UID=1000
ARG GID=1000

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g "${GID}" odea && \
    adduser -u "${UID}" -G odea -D -s /sbin/nologin odea

COPY --from=builder /out/odea-server /usr/local/bin/odea-server
COPY --chown=odea:odea web/ /app/static/

ENV ODEA_LISTEN_ADDR=0.0.0.0:8080 \
    ODEA_STATIC_DIR=/app/static

USER odea
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/odea-server"]
