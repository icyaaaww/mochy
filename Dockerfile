# The server image: the cloud form (PostgreSQL, S3, OIDC, optionally the
# Docker sandbox through the host's docker.sock). Build from this directory:
#
#   docker build --build-arg VERSION=$(git rev-parse HEAD) -t mochy .
#
# No configuration is copied in: the deploy file, the DSN and the keys come
# from the deployment (docker-compose.yml).

FROM golang:1.26-alpine AS builder

WORKDIR /build

# Module metadata for local SDK replacements is needed during the download.
COPY go.mod go.sum ./
COPY third_party/eino-claude/go.mod third_party/eino-claude/go.sum ./third_party/eino-claude/
COPY third_party/eino-openai-acl/go.mod third_party/eino-openai-acl/go.sum ./third_party/eino-openai-acl/
RUN go mod download && go mod verify

COPY . .

# Both store drivers are pure Go, so the binary is static. VERSION is what
# GET /api/health reports.
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /build/server ./cmd/server

FROM alpine:3.21

# ca-certificates for HTTPS to model vendors, OIDC and S3; su-exec for the
# entrypoint to drop root; tzdata for TZ.
RUN apk add --no-cache ca-certificates su-exec tzdata

# The server runs as uid 1000; the entrypoint starts as root only to join
# the group of a mounted docker.sock and to own the data volume.
RUN addgroup -g 1000 appuser && adduser -D -u 1000 -G appuser appuser

WORKDIR /app
RUN mkdir -p /app/configs /app/logs /app/data/state && chown -R appuser:appuser /app

COPY --from=builder --chown=appuser:appuser /build/server /app/server
COPY --chown=root:root scripts/docker-entrypoint.sh /app/docker-entrypoint.sh
RUN chmod 755 /app/docker-entrypoint.sh

# Inside a container the server is reached through a port mapping, so it
# listens on every address; that is the cloud form's.
ENV MOCHY_FORM=cloud \
    MOCHY_LISTEN=:52538 \
    MOCHY_STATE_DIR=/app/data/state

EXPOSE 52538

ARG VERSION=dev
LABEL org.opencontainers.image.revision="${VERSION}" \
      org.opencontainers.image.source="https://github.com/mochyai/mochy" \
      org.opencontainers.image.description="Mochy server"

ENTRYPOINT ["/app/docker-entrypoint.sh"]
CMD ["/app/server", "-conf", "/app/configs/config.yaml"]
