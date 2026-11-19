#!/bin/bash
# Cross-compiles the user-machine client, mochy, for macOS, Linux and
# Windows as mochy-<os>-<arch> (.exe on Windows), with SHA256SUMS and the
# install scripts beside them: a deployment mirrors the whole folder and
# points machines.download_url at it. It publishes nothing.
# Usage: scripts/client/build.sh [version] [out-dir]
# A relative out-dir is relative to the directory you run this from; the
# default (dist/mochy) is relative to the module root.
set -euo pipefail

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
VERSION="${VERSION#machine-}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="${2:-$ROOT/dist/mochy}"
# Resolve before changing directory, so a relative path means the caller's cwd.
[[ "$OUT" = /* ]] || OUT="$PWD/$OUT"
cd "$ROOT"
mkdir -p "$OUT"

for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  bin="$OUT/mochy-$os-$arch"
  [[ "$os" = windows ]] && bin+=".exe"
  echo "building $bin ($VERSION)"
  GOWORK=off CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$bin" ./cmd/mochy
done

(cd "$OUT" && shasum -a 256 mochy-* > SHA256SUMS)
cp scripts/client/install.sh scripts/client/install.ps1 "$OUT/"
echo "done: $OUT"
