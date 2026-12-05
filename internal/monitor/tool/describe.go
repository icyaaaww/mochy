package tool

// monitorDescription is the Monitor tool's contract for the model: the
// check command's rules, the schedule's and the lifetime's. Its rules are
// the monitor domain's; the numbers are its limits.
const monitorDescription = `Creates a monitor: a persistent check that wakes this conversation later, without anyone writing. Returns its task_id, the first time it fires and when it expires. Stop it with TaskStop(task_id).

When it fires you get a notice with the prompt (and the check's output), and you continue that task within what the user has already asked for.

Schedule: give exactly one of interval_ms (repeating) and at (once, an RFC 3339 time with a UTC offset). You cannot see the current time: run ` + "`date`" + ` before you use at, and check the absolute times the result returns. A monitor expires after expires_in_ms (default 7 days, at most 30): an at later than 7 days from now needs a larger expires_in_ms. An expired monitor ends quietly; do not recreate it unless the user still wants it.

command (optional) is a check that gates the notice:
 - It runs once per tick in a fresh shell of the current environment and must exit on its own: no loop, sleep or --watch. It is killed after 60 seconds, which counts as a failed check.
 - Output is the event: empty output (or only whitespace) means nothing happened and does not wake you, whatever the exit code; any output wakes you with the output and the exit code. So ` + "`... | grep fail`" + ` matching nothing is quiet, and an error message is an event.
 - stdout and stderr are merged: silence noisy commands (curl -s, git -q). At most 1 MiB is read per tick; more is an error.
 - Output identical to the last event is skipped until a tick with empty output comes between. Print identifying ids (a run id, a commit), not timestamps, so a new event reads as new.
 - Exit codes 126 and 127 (not executable, not found) are errors. After 5 failed checks in a row the monitor ends and tells you.
 - Without a command every tick wakes you, so a repeating monitor without one runs at most every 10 minutes.
 - The command stays in the environment it was created in. If that environment has kind=user_machine, the command runs directly on the user's real computer, not in a sandbox. It cannot be reset: ask the user before installing software, deleting files, or changing system or global configuration.

A monitor with at ends after its first completed check. An interval monitor with recurring false ends after its first notice.

Monitors outlive restarts and context compaction: call MonitorList before creating one, so you do not create it twice.`
