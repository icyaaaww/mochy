# Optional pre-warmed Debian sandbox image for Mochy (ghcr.io/mochyai/sandbox:debian).
# Multi-arch (linux/amd64, linux/arm64). Mochy also works out of the box on stock
# debian:bookworm-slim via the staged sandbox-helper binary.
FROM debian:bookworm-slim

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8

RUN apt-get update && apt-get install -y --no-install-recommends \
    bash \
    build-essential \
    ca-certificates \
    curl \
    git \
    gnupg \
    jq \
    openssh-client \
    procps \
    python3 \
    python3-pip \
    python3-venv \
    ripgrep \
    sqlite3 \
    unzip \
    xz-utils \
    zip \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /root
CMD ["sleep", "infinity"]
