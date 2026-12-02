#!/usr/bin/env bash
# Shape guard: file length and files per directory, over files tracked by git.
#
#   scripts/guard/shape.sh             check; exit 1 on any violation
#
# Limits live in shape.conf next to this script. The exception list that once held the files
# over a hard limit is empty and gone, so a hard limit is a plain ban (AGENTS.md section 6).
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=/dev/null
. "$here/shape.conf"
root=$(cd "$here/$SHAPE_ROOT" && pwd)

cd "$root"
files=$(git ls-files -- . | grep -E "$SHAPE_INCLUDE" | grep -Ev "${SHAPE_EXCLUDE:-^$}" || true)
[ -z "$files" ] && { echo "shape: no files matched" >&2; exit 1; }

# "<lines> <path>" for every file; wc's trailing total line is dropped by awk below.
counts=$(printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 wc -l | awk '$2 != "total" {print $1, $2}')

printf '%s\n' "$counts" | awk -v test_re="$SHAPE_TEST" \
  -v soft="$FILE_SOFT" -v hard="$FILE_HARD" -v test_hard="$TEST_HARD" \
  -v dir_warn="$DIR_WARN" -v dir_error="$DIR_ERROR" '
  {
    n = $1 + 0; f = $2
    is_test = (f ~ test_re)
    limit = is_test ? test_hard : hard
    if (!is_test) {
      d = f; if (!sub(/\/[^\/]*$/, "", d)) d = "."
      dirs[d]++
    }
    if (n > limit)            { printf "FAIL %s: %d lines, hard limit %d\n", f, n, limit; bad++ }
    else if (!is_test && n > soft) { printf "warn %s: %d lines, soft limit %d\n", f, n, soft }
  }
  END {
    for (d in dirs) {
      n = dirs[d]
      if (n > dir_error)        { printf "FAIL %s/: %d files, limit %d\n", d, n, dir_error; bad++ }
      else if (n > dir_warn)    { printf "warn %s/: %d files, soft limit %d\n", d, n, dir_warn }
    }
    if (bad) {
      printf "shape: %d violation(s)\n", bad
      print "shape: over a size limit, move a cohesive part out: an abstraction, or a sub-domain with a clear boundary. Do not squeeze natural code to fit (AGENTS.md section 6)."
      exit 1
    }
    print "shape: ok"
  }
'
