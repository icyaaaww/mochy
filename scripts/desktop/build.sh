#!/bin/bash
# Builds the desktop app: the frontend into cmd/desktop/frontend for
# go:embed, then the desktop binary for each target, cgo-free (Wails'
# purego backend), so any host builds every target. A darwin target
# becomes Mochy-<arch>.app, ad-hoc signed (codesign is on macOS only), and
# Mochy-darwin-<arch>.tar.gz holding it as Mochy.app for install.sh; a
# linux target becomes mochy-desktop-linux-<arch>.tar.gz with a .desktop
# entry and the icon. The out-dir also gets SHA256SUMS of the packages and
# install-desktop.sh, a folder install-desktop.sh installs from; a release
# publishes it merged with the client's (.github/workflows/release.yml).
# Nothing is notarized.
# Usage: scripts/desktop/build.sh [version] [out-dir] [os/arch ...]
# The default targets are darwin/arm64, darwin/amd64 and linux/amd64;
# out-dir defaults to dist/desktop under the module root.
set -euo pipefail

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="${2:-$ROOT/dist/desktop}"
[[ "$OUT" = /* ]] || OUT="$PWD/$OUT"
shift $(( $# < 2 ? $# : 2 ))
TARGETS=("$@")
[[ ${#TARGETS[@]} -gt 0 ]] || TARGETS=(darwin/arm64 darwin/amd64 linux/amd64)
BUNDLE_ID="${BUNDLE_ID:-io.github.mochyai.mochy}"
cd "$ROOT"
mkdir -p "$OUT"

echo "building the frontend"
# The desktop app serves the page itself: same origin, its launch cookie, no sign-in.
# Every VITE_* the page reads is pinned here, above anything web/.env* or the shell sets.
(cd web && bun install --frozen-lockfile &&
  VITE_API_BASE_URL= VITE_ENABLE_AUTH=false VITE_ENABLE_DEV_ROUTES=false \
    VITE_ENABLE_CLIENT_EXECUTOR=false VITE_ALLOW_UNAUTHENTICATED_CLIENT_EXECUTOR=false \
    VITE_COMMIT_HASH="$(git rev-parse HEAD 2>/dev/null || echo dev)" bun run build)
EMBED=cmd/desktop/frontend
find "$EMBED" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
cp -R web/dist/. "$EMBED/"
ICON="$EMBED/icon-512.png"

for target in "${TARGETS[@]}"; do
  os="${target%/*}"
  arch="${target#*/}"
  bin="$OUT/mochy-desktop-$os-$arch"
  echo "building $bin ($VERSION)"
  GOWORK=off CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -tags purego -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$bin" ./cmd/desktop
  case "$os" in
  darwin)
    app="$OUT/Mochy-$arch.app"
    rm -rf "$app"
    mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
    mv "$bin" "$app/Contents/MacOS/mochy-desktop"
    plist_version="${VERSION#v}"
    plist_version="${plist_version//\//-}"
    sed -e "s|@VERSION@|$plist_version|g" -e "s|@BUNDLE_ID@|$BUNDLE_ID|g" \
      scripts/desktop/Info.plist > "$app/Contents/Info.plist"
    if command -v iconutil >/dev/null; then
      set_dir="$(mktemp -d)/Mochy.iconset"
      mkdir -p "$set_dir"
      for size in 16 32 128 256 512; do
        sips -z $size $size "$ICON" --out "$set_dir/icon_${size}x${size}.png" >/dev/null
        sips -z $((size * 2)) $((size * 2)) "$ICON" --out "$set_dir/icon_${size}x${size}@2x.png" >/dev/null
      done
      iconutil -c icns "$set_dir" -o "$app/Contents/Resources/Mochy.icns"
      rm -rf "$(dirname "$set_dir")"
    fi
    if command -v codesign >/dev/null; then
      codesign --force --deep --sign - "$app"
    fi
    stage="$(mktemp -d)"
    cp -R "$app" "$stage/Mochy.app"
    COPYFILE_DISABLE=1 tar -C "$stage" -czf "$OUT/Mochy-darwin-$arch.tar.gz" Mochy.app
    rm -rf "$stage"
    ;;
  linux)
    stage="$(mktemp -d)/mochy-desktop"
    mkdir -p "$stage"
    mv "$bin" "$stage/mochy-desktop"
    cp scripts/desktop/mochy.desktop "$stage/"
    cp "$ICON" "$stage/mochy.png"
    tar -C "$(dirname "$stage")" -czf "$OUT/mochy-desktop-linux-$arch.tar.gz" mochy-desktop
    rm -rf "$(dirname "$stage")"
    ;;
  *)
    echo "$os: no desktop package yet (cmd/desktop builds for darwin and linux)" >&2
    exit 1
    ;;
  esac
done
cp scripts/desktop/install.sh "$OUT/install-desktop.sh"
(cd "$OUT" && shasum -a 256 ./*.tar.gz | sed 's#  \./#  #' > SHA256SUMS)
echo "done: $OUT"
