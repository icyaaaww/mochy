package tool

// monitorDescription is the Monitor tool's contract for the model: the
// sources, the check command's rules and the stream's, the schedule's and
// the lifetime's. Its rules are the monitor domain's; the numbers are its
// limits.
const monitorDescription = `Creates a persistent monitor that wakes this conversation later without user input. Returns task_id; stop with TaskStop(task_id). Monitors survive restarts and context compaction — after compaction or when unsure if one exists, call MonitorList first to avoid duplicates. When it fires, continue the task within what the user already asked for.

Scheduled monitors (give at most one of interval_ms, at, cron):
- Use at for a single time, interval_ms for fixed spacing, or cron for wall-clock times in the user's time zone. Before at, run ` + "`date`" + ` (you cannot see current time) and pass a future RFC 3339 timestamp with UTC offset, never relative text; for short delays add a few seconds for call latency. Check next_fire_at (and time_zone, time_zone_defaulted for cron).
- Without command, every tick wakes you, so repeating schedules need >= 10 minutes between ticks (cron matches included).
- With command (check): runs once per tick in a fresh shell and must exit within 60s (no loop, sleep, or --watch). Empty/whitespace output is quiet regardless of exit code; any output wakes you with output and exit code, except output identical to the last event is skipped until an empty tick comes between (print run/commit IDs, not timestamps). Exit 126/127, 60s timeout, or >1 MiB fail the check; 5 in a row end the monitor and tell you.

Stream monitors (command alone, no interval_ms/at/cron):
- Starts once and runs until exit. Each non-blank line wakes you (lines arriving together or while unread are batched); when the command exits you get a final notice with its exit code, and the monitor ends. Keeps cloud environments awake.
- Filter in the command so it prints only wake-up lines, and flush every pipe stage (grep --line-buffered, awk with fflush(), sed -u; no final head).
- Do not leave an unbounded stream (tail -f, while true) running just to wait for one condition — make the command exit once done, or use a scheduled check (at, or interval_ms/cron with recurring=false).

Commands stay in the creation environment (type=user_machine runs on the user's real computer: ask before installing software, deleting files, or changing global config). Stdin is closed and stdout/stderr are merged — silence noise (curl -s, 2>/dev/null) and print failure states too, since silence means quiet.`

// outputDescription is the MonitorOutput tool's contract.
const outputDescription = `Reads a stream monitor's output from a byte offset (including lines skipped or truncated in a notice), without waiting for new output. Returns {from, to, text}.`
