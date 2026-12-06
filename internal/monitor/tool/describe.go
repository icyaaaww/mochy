package tool

// monitorDescription is the Monitor tool's contract for the model: the
// sources, the check command's rules and the stream's, the schedule's and
// the lifetime's. Its rules are the monitor domain's; the numbers are its
// limits.
const monitorDescription = `Creates a monitor: a persistent watch that wakes this conversation later, without anyone writing. Returns its task_id; stop it with TaskStop(task_id).

When it fires you get a notice with the prompt and what triggered it, and you continue that task within what the user has already asked for. Keep prompt brief: reference active skills by name instead of copying full instructions. A run a monitor wakes uses the settings of this conversation's last run.

What triggers it:
 - interval_ms (repeating), at (once) or cron (a wall-clock rule): a clock. Give at most one of them. A command, if given, is a check run on each tick (below).
 - command alone, with none of interval_ms, at and cron: a stream. The command starts once and keeps running; every line it prints is an event (below).
 - A wall-clock time, every day at 9:00 or once on a given day at 18:00, is a cron rule in the user's time zone: five fields, minute hour day-of-month month day-of-week, such as "0 9 * * 1-5" (lists, ranges, steps and names like MON or JAN; no @daily, no seconds). For one time, add recurring false. Give timezone (an IANA name) only when the user names another zone. The result names the zone used, with time_zone_defaulted when the user has none set and UTC was taken, and the next fire time with its offset; check them. A time the clock skips for daylight saving fires when the clock jumps; a time it repeats fires once.
 - at is for an absolute or relative instant ("in 30 minutes"): an RFC 3339 time with a UTC offset. You cannot see the current time: run ` + "`date`" + ` before you use at, and check the absolute times the result returns.

A check (command with interval_ms, at or cron) gates the notice:
 - It runs once per tick in a fresh shell of the current environment and must exit on its own: no loop, sleep or --watch. It is killed after 60 seconds, which counts as a failed check.
 - Output is the event: empty output (or only whitespace) means nothing happened and does not wake you, whatever the exit code; any output wakes you with the output and the exit code. So ` + "`... | grep fail`" + ` matching nothing is quiet, and an error message is an event.
 - stdout and stderr are merged: silence noisy commands (curl -s, git -q). At most 1 MiB is read per tick; more is an error.
 - Output identical to the last event is skipped until a tick with empty output comes between. Print identifying ids (a run id, a commit), not timestamps, so a new event reads as new.
 - Exit codes 126 and 127 (not executable, not found) are errors. After 5 failed checks in a row the monitor ends and tells you.
 - Without a command every tick wakes you, so a repeating monitor without one runs at most every 10 minutes (a cron rule's closest two matches included).

A stream (command alone) runs until it exits:
 - Each non-blank line of output is an event; lines that arrive together come in one notice, and while a notice waits unread the next lines gather behind it. Filter in the command so it prints only what should wake you: everything it prints does.
 - Every stage of a pipe must flush each line, or lines arrive late or never: grep --line-buffered, awk with fflush(), sed -u; do not end the pipe with head.
 - stdout and stderr are merged: send diagnostics you do not want to be woken by to 2>/dev/null.
 - Match failures too, not only success: silence does not mean all is well.
 - Do not use a stream to wait for one thing; a check with at, interval_ms or cron (and recurring false) suits that.
 - A notice carries at most 200 lines of 1000 characters, about 100 lines a minute when output is heavy. Lines it skips, and the full text of long lines, stay in the output: the notice gives their byte offsets, and MonitorOutput reads them. Output older than 64 MiB is dropped (on a user's computer with an older mochy, it is all kept).
 - When the command exits you get a last notice with its exit code, and the monitor ends.
 - A stream never expires unless you pass expires_in_ms.

The command stays in the environment it was created in. If that environment has kind=user_machine, the command runs directly on the user's real computer, not in a sandbox. It cannot be reset: ask the user before installing software, deleting files, or changing system or global configuration.

A clock monitor expires after expires_in_ms (default 7 days, at most 30): an at, or a cron rule's first match, later than 7 days from now needs a larger expires_in_ms. An expired monitor ends quietly; do not recreate it unless the user still wants it. A monitor with at ends after its first completed check. With recurring false, an interval or cron monitor ends after its first notice (with a command, a cron monitor keeps checking at later matches until one delivers), and a stream after its first lines.

Monitors outlive restarts and context compaction: call MonitorList before creating one, so you do not create it twice.`

// outputDescription is the MonitorOutput tool's contract.
const outputDescription = `Reads the output of a stream monitor (one created with a command and none of interval_ms, at and cron), from a byte offset its notices give: the lines a notice skipped, or the full text of a line it cut short. Returns the text read and the bytes it spans (from, to); read on from to for more. It does not wait for new output: at the end of the output so far it returns what there is.

Output older than the newest 64 MiB has been dropped; a read from there says how many bytes were dropped and starts at the oldest byte kept. After the monitor ends its output is let go, at the latest when MonitorList stops listing it; a read after that says so.`
