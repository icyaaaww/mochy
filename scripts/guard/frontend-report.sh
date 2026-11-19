#!/usr/bin/env bash
# Release check for the browser acceptance (docs/verification.md 8.2): the e2e-frontend reports a
# release attaches are the ones this checkout produced.
#
#   scripts/guard/frontend-report.sh
#
# Run it from a clean checkout of the release candidate, after `make -C e2e-frontend old run
# multi`. It fails when the tree is dirty, when a report is missing, or when a new-server report's
# server.commit is not HEAD: a report of an older commit passes `make table` on its own, because
# the table only requires the new-server reports to agree with each other (report/gate.go). Then it runs
# `make -C e2e-frontend table`, which fails on a new-server regression, a new-server failure old never ran, or
# reports that cannot be set side by side (a dirty checkout, a partial run, another frontend commit).
# The report paths are the ones the Makefile's table target lists.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)
fe="$root/e2e-frontend"

[ -z "$(git -C "$root" status --porcelain)" ] || { echo "frontend-report: the checkout has uncommitted changes" >&2; exit 1; }
head=$(git -C "$root" rev-parse HEAD)

reports=$( (grep -oE '\.cache/[A-Za-z0-9_./-]*report\.json' "$fe/Makefile" || true) | sort -u)
[ -n "$reports" ] || { echo "frontend-report: no report path in $fe/Makefile" >&2; exit 1; }

bad=0
for rel in $reports; do
  case "$rel" in .cache/old/*) continue ;; esac # the baseline is the old system's own commit
  if [ ! -f "$fe/$rel" ]; then echo "FAIL $rel: missing" >&2; bad=$((bad + 1)); continue; fi
  got=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["server"]["commit"])' "$fe/$rel")
  [ "$got" = "$head" ] || { echo "FAIL $rel: server.commit $got, want $head" >&2; bad=$((bad + 1)); }
done
[ "$bad" -eq 0 ] || { echo "frontend-report: $bad report(s) not of $head; rerun make -C e2e-frontend old run multi" >&2; exit 1; }

make -C "$fe" table
