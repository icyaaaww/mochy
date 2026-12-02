#!/usr/bin/env bash
# Shape guard: file length and files per directory, over files tracked by git.
#
#   scripts/guard/shape.sh             check; exit 1 on any violation
#   scripts/guard/shape.sh --baseline  print exception lines for everything over a hard limit
#
# Limits live in shape.conf next to this script. Files already over a hard limit are listed
# in shape-exceptions.txt with their own ceiling; a ceiling may only go down. An exception
# that no longer exists, or that the file now fits under the normal limit, fails the check
# so the list keeps shrinking.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=/dev/null
. "$here/shape.conf"
root=$(cd "$here/$SHAPE_ROOT" && pwd)
exceptions="$here/shape-exceptions.txt"
mode=check
[ "${1:-}" = "--baseline" ] && mode=baseline

cd "$root"
files=$(git ls-files -- . | grep -E "$SHAPE_INCLUDE" | grep -Ev "${SHAPE_EXCLUDE:-^$}" || true)
[ -z "$files" ] && { echo "shape: no files matched" >&2; exit 1; }

# "<lines> <path>" for every file; wc's trailing total line is dropped by awk below.
counts=$(printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 wc -l | awk '$2 != "total" {print $1, $2}')

touch "$exceptions"
printf '%s\n' "$counts" | awk -v mode="$mode" -v exfile="$exceptions" -v test_re="$SHAPE_TEST" \
  -v soft="$FILE_SOFT" -v hard="$FILE_HARD" -v test_hard="$TEST_HARD" \
  -v dir_warn="$DIR_WARN" -v dir_error="$DIR_ERROR" '
  BEGIN {                                       # shape-exceptions.txt: "<path> <ceiling>"
    while ((getline line < exfile) > 0) {
      if (line ~ /^[[:space:]]*(#|$)/) continue
      split(line, p, /[[:space:]]+/); ceil[p[1]] = p[2] + 0
    }
  }
  {
    n = $1 + 0; f = $2
    is_test = (f ~ test_re)
    limit = is_test ? test_hard : hard
    if (!is_test) {
      d = f; if (!sub(/\/[^\/]*$/, "", d)) d = "."
      dirs[d]++
    }
    if (mode == "baseline") { if (n > limit) print f, n; next }
    if (f in ceil) {
      used[f] = 1
      if (n > ceil[f])        { printf "FAIL %s: %d lines, above its recorded ceiling %d\n", f, n, ceil[f]; bad++ }
      else if (n <= limit)    { printf "FAIL %s: %d lines now fits the limit %d; delete its exception\n", f, n, limit; bad++ }
      else if (n < ceil[f])   { printf "note %s: %d lines; lower its ceiling from %d\n", f, n, ceil[f] }
      next
    }
    if (n > limit)            { printf "FAIL %s: %d lines, hard limit %d\n", f, n, limit; bad++ }
    else if (!is_test && n > soft) { printf "warn %s: %d lines, soft limit %d\n", f, n, soft }
  }
  END {
    for (d in dirs) {
      key = "dir:" d; n = dirs[d]
      if (mode == "baseline") { if (n > dir_error) print key, n; continue }
      if (key in ceil) {
        used[key] = 1
        if (n > ceil[key])      { printf "FAIL %s/: %d files, above its recorded ceiling %d\n", d, n, ceil[key]; bad++ }
        else if (n <= dir_error) { printf "FAIL %s/: %d files now fits the limit %d; delete its exception\n", d, n, dir_error; bad++ }
        else if (n < ceil[key]) { printf "note %s/: %d files; lower its ceiling from %d\n", d, n, ceil[key] }
        continue
      }
      if (n > dir_error)        { printf "FAIL %s/: %d files, limit %d\n", d, n, dir_error; bad++ }
      else if (n > dir_warn)    { printf "warn %s/: %d files, soft limit %d\n", d, n, dir_warn }
    }
    if (mode == "baseline") exit 0
    for (k in ceil) if (!(k in used)) { printf "FAIL %s: exception for a path that no longer exists; delete it\n", k; bad++ }
    if (bad) {
      printf "shape: %d violation(s)\n", bad
      print "shape: over a size limit, move a cohesive part out: an abstraction, or a sub-domain with a clear boundary. Do not squeeze natural code to fit (AGENTS.md section 7)."
      exit 1
    }
    print "shape: ok"
  }
'
