#!/usr/bin/env bash
# Rollback compatibility: the server built from BASE (the release this change
# replaces) must still serve a database this build migrated, because a failed
# release rolls back to it after the new migrations ran.
#
#   scripts/rollback-check.sh BASE      BASE is a commit, e.g. the target branch's tip
#
# Builds BASE's cmd/server from its own sources, then runs the e2e case
# TestRollbackCompat against PostgreSQL (TEST_DATABASE_DSN, required): BASE
# writes, this build migrates and writes, BASE starts again and reads and
# writes. A BASE without cmd/server (before this module existed) has nothing
# to roll back to and is reported as skipped.
#
# The identity tables kept for one release belong to the last release before
# the login rewrite, which may be older than BASE: it still exchanges
# identity tickets and reads the profile's authority and avatar columns. The
# script finds the commit that removed app/ticket.go, builds its parent when
# that is not BASE itself, and runs TestRollbackIdentityCompat on it too.
set -euo pipefail

base=${1:?usage: $0 BASE}
: "${TEST_DATABASE_DSN:?TEST_DATABASE_DSN must name the PostgreSQL to run on}"
here=$(cd "$(dirname "$0")" && pwd)
module=$(cd "$here/.." && pwd)
prefix=$(git -C "$module" rev-parse --show-prefix)
top=$(git -C "$module" rev-parse --show-toplevel)
rev=$(git -C "$module" rev-parse --verify "$base^{commit}")

if ! git -C "$module" cat-file -e "$rev:${prefix}cmd/server/main.go" 2>/dev/null; then
  echo "rollback-check: skipped: $rev has no ${prefix}cmd/server to roll back to"
  exit 0
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/base"
git -C "$top" archive --format=tar "$rev" -- "${prefix:-.}" | tar -x -C "$work/base"
(cd "$work/base/$prefix" && GOWORK=off go build -o "$work/previous-server" ./cmd/server)

# The last release that exchanged identity tickets. If BASE still has the
# ticket provider, BASE is that release; otherwise the deletion commit's
# parent is, when the repository's history reaches it.
ticket_rev=""
if git -C "$module" cat-file -e "$rev:${prefix}internal/identity/app/ticket.go" 2>/dev/null; then
  ticket_rev=$rev
else
  gone=$(git -C "$module" log --format=%H -1 "$rev" -- ":(top)${prefix}internal/identity/app/ticket.go" 2>/dev/null || true)
  if [ -n "$gone" ] && git -C "$module" cat-file -e "${gone}^:${prefix}internal/identity/app/ticket.go" 2>/dev/null; then
    ticket_rev=$(git -C "$module" rev-parse "${gone}^")
  fi
fi
ticket_server=""
if [ -n "$ticket_rev" ]; then
  if [ "$ticket_rev" = "$rev" ]; then
    ticket_server="$work/previous-server"
  else
    mkdir -p "$work/ticket"
    git -C "$top" archive --format=tar "$ticket_rev" -- "${prefix:-.}" | tar -x -C "$work/ticket"
    (cd "$work/ticket/$prefix" && GOWORK=off go build -o "$work/ticket-server" ./cmd/server)
    ticket_server="$work/ticket-server"
  fi
fi

run='^TestRollbackCompat$'
wants=$(printf '%s\n%s\n%s\n%s' \
  '--- PASS: TestRollbackCompat' \
  '--- PASS: TestRollbackCompat/salvage_dual_node_compat' \
  '--- PASS: TestRollbackCompat/salvage_open_keep_takeover' \
  '--- PASS: TestRollbackCompat/salvage_deferred_stop_rollback')
if [ -n "$ticket_server" ]; then
  run='^(TestRollbackCompat|TestRollbackIdentityCompat)$'
  wants=$(printf '%s\n%s' "$wants" '--- PASS: TestRollbackIdentityCompat')
  echo "rollback-check: the ticket-era release is $ticket_rev"
else
  echo "rollback-check: no ticket-era release in history; identity compatibility not run"
fi

out="$work/test.out"
status=0
(cd "$module" && GOWORK=off MOCHY_REQUIRE_PG=1 MOCHY_PREV_SERVER="$work/previous-server" \
  MOCHY_TICKET_SERVER="$ticket_server" \
  go test -count=1 -tags e2e -run "$run" -v ./internal/e2e/) > "$out" 2>&1 || status=$?
cat "$out"
# A skip would read as a pass: every case that has a binary must have run.
if [ $status -ne 0 ]; then
  echo "rollback-check: FAIL: $rev cannot serve the database this build migrated"
  exit 1
fi
while IFS= read -r want; do
  if ! grep -q -- "$want" "$out"; then
    echo "rollback-check: FAIL: $want did not run"
    exit 1
  fi
done <<< "$wants"
echo "rollback-check: ok: $rev serves the database this build migrated"