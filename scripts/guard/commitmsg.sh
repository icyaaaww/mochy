#!/usr/bin/env bash
# Commit messages of this module: `type(scope): summary` (AGENTS.md section 7).
#
#   scripts/guard/commitmsg.sh --hook FILE         commit-msg hook: FILE is the message; checked
#                                                  only when the commit touches this module
#   scripts/guard/commitmsg.sh --range BASE..HEAD  every non-merge commit in the range that touches
#                                                  this module (CI)
#
# type is one of feat, fix, perf, refactor, test, docs, chore; scope is the context or area. Only
# commits after CUTOFF are held to it: the history before the rule was checked is left as it is.
# A merge, and git's own fixup!/squash!/amend! subjects, pass.
set -euo pipefail

CUTOFF=ac3ccc7e3617410987f334b79b284d1dd1660caa
SUBJECT='^(feat|fix|perf|refactor|test|docs|chore)\([a-z0-9][a-z0-9/._-]*\): [^ ].*[^ ]$'

here=$(cd "$(dirname "$0")" && pwd)
module=$(cd "$here/../.." && pwd)
# A hook runs with GIT_DIR set in a worktree; git rediscovers the repository from the module.
unset GIT_DIR

# ok SUBJECT: 0 when the subject line is in the format or exempt.
ok() {
  case "$1" in Merge\ * | fixup!\ * | squash!\ * | amend!\ *) return 0 ;; esac
  printf '%s\n' "$1" | grep -qE -- "$SUBJECT"
}

hint="want: type(scope): summary, type one of feat fix perf refactor test docs chore (AGENTS.md section 7)"

case "${1:-}" in
  --hook)
    msg="${2:?--hook needs the message file}"
    [ -n "$(git -C "$module" diff --cached --name-only -- .)" ] || exit 0
    subject=$(grep -v '^#' "$msg" | sed -n '/[^[:space:]]/{p;q;}')
    ok "$subject" && exit 0
    echo "commit-msg: \"$subject\"; $hint" >&2
    exit 1
    ;;
  --range)
    range="${2:?--range needs BASE..HEAD}"
    not=()
    git -C "$module" cat-file -e "$CUTOFF^{commit}" 2>/dev/null && not=(--not "$CUTOFF")
    bad=0
    while IFS=' ' read -r sha subject; do
      ok "$subject" && continue
      echo "FAIL ${sha:0:12} \"$subject\""
      bad=$((bad + 1))
    done < <(git -C "$module" log --no-merges --format='%H %s' "$range" ${not[@]+"${not[@]}"} -- .)
    if [ "$bad" -gt 0 ]; then echo "commitmsg: $bad commit(s); $hint"; exit 1; fi
    echo "commitmsg: ok"
    ;;
  *) echo "usage: $0 --hook FILE | --range BASE..HEAD" >&2; exit 2 ;;
esac
