#!/bin/sh
# Installs the Mochy desktop app on macOS:
#   curl -fsSL <download-url>/install-desktop.sh | sh
# It downloads the app for this Mac's CPU, checks it against SHA256SUMS and
# puts Mochy.app in /Applications, or ~/Applications when /Applications is
# not writable. A file curl downloads carries no quarantine mark, so the
# ad-hoc signed app opens without a Gatekeeper prompt.
# --download-url (or MOCHY_DOWNLOAD_URL) is the folder holding the packages
# and SHA256SUMS; it defaults to the latest GitHub release.
# MOCHY_APPS overrides the folder the app goes into.
set -eu

DEFAULT_URL=https://github.com/mochyai/mochy/releases/latest/download

fail() {
	echo "mochy install: $*" >&2
	exit 1
}

main() {
	base="${MOCHY_DOWNLOAD_URL:-$DEFAULT_URL}"
	while [ $# -gt 0 ]; do
		case "$1" in
		--download-url) [ $# -ge 2 ] || fail "--download-url needs a URL"; base="$2"; shift 2 ;;
		*) fail "unknown option $1" ;;
		esac
	done
	base="${base%/}"

	[ "$(uname -s)" = Darwin ] || fail "the desktop app is for macOS; on $(uname -s) run the server instead"
	case "$(uname -m)" in
	x86_64) arch=amd64 ;;
	arm64) arch=arm64 ;;
	*) fail "unsupported CPU $(uname -m)" ;;
	esac
	file="Mochy-darwin-$arch.tar.gz"

	apps="${MOCHY_APPS:-/Applications}"
	if [ -z "${MOCHY_APPS:-}" ] && [ ! -w /Applications ]; then
		apps="$HOME/Applications"
	fi

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
	echo "Downloading $file from $base"
	curl -fsSL "$base/$file" -o "$tmp/$file"
	curl -fsSL "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"
	want="$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")"
	[ -n "$want" ] || fail "$file is not listed in SHA256SUMS"
	[ "$(shasum -a 256 "$tmp/$file" | cut -d ' ' -f 1)" = "$want" ] || fail "checksum mismatch for $file"

	tar -xzf "$tmp/$file" -C "$tmp"
	[ -d "$tmp/Mochy.app" ] || fail "$file holds no Mochy.app"
	mkdir -p "$apps"
	# Move the new app in beside the old one, then swap: a failed copy leaves
	# the installed app as it was, and a running Mochy keeps its files.
	rm -rf "$apps/.Mochy.app.new"
	mv "$tmp/Mochy.app" "$apps/.Mochy.app.new"
	rm -rf "$apps/Mochy.app"
	mv "$apps/.Mochy.app.new" "$apps/Mochy.app"
	echo "Installed $apps/Mochy.app"
	if pgrep -xq mochy-desktop; then
		echo "Mochy is running; quit it and open it again to use this version."
	else
		open "$apps/Mochy.app"
	fi
}

main "$@"
