"""Check go test -json results. A parent can pass even when a child skips."""

import json
import sys

PACKAGE = "github.com/mochyai/mochy/internal/e2e"
required = {
    "TestRollbackCompat",
    "TestRollbackCompat/salvage_dual_node_compat",
    "TestRollbackCompat/salvage_open_keep_takeover",
    "TestRollbackCompat/salvage_deferred_stop_rollback",
    "TestRollbackCompat/native_epoch_and_delta_compat",
    "TestRollbackCompat/native_compaction_upto_compat",
    "TestRollbackCompat/native_delegate_fork_compat",
}
if sys.argv[1]:
    required.add("TestRollbackIdentityCompat")

passed = set()
failed = set()
for line in sys.stdin:
    event = json.loads(line)
    sys.stdout.write(event.get("Output", ""))
    if event.get("Package") != PACKAGE:
        continue
    name = event.get("Test", PACKAGE)
    if event["Action"] == "pass":
        passed.add(name)
    elif event["Action"] in ("skip", "fail"):
        failed.add(name)

missing = (required | {PACKAGE}) - passed
for name in sorted(missing | failed):
    print(f"rollback-check: FAIL: {name} did not pass", file=sys.stderr)
if missing or failed:
    sys.exit(1)
