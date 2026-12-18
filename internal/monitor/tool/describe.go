package tool

// monitorDescription is the Monitor tool's contract for the model: the
// sources, the check command's rules and the stream's, the schedule's and
// the lifetime's. Its rules are the monitor domain's; the numbers are its
// limits.
const monitorDescription = `Creates a persistent monitor that wakes this conversation later without user input. Returns task_id; stop with TaskStop(task_id). Monitors survive restarts and context compaction — after compaction or when unsure if one exists, call MonitorList first to avoid duplicates.

Trigger modes:
- Clock (at most one of interval_ms, at, cron): wakes on schedule, optionally gated by a check command. Without command, every tick wakes you, so repeating schedules need >= 10m spacing (cron matches included). Use cron for wall-clock times ("every day at 9:00") in the user's time zone, and at for a single instant (compute an RFC 3339 timestamp — never pass relative text; for short delays add a few seconds for call latency). You cannot see current time: run ` + "`date`" + ` before at; check next_fire_at (plus time_zone and time_zone_defaulted for cron).
- Stream (command alone, no interval_ms/at/cron): runs once until exit; each non-blank line wakes you (batched while unread), ending with an exit-code notice. For one-off waits, prefer at, or interval_ms/cron with recurring=false.

Command rules:
- Shared: pinned to creation environment (kind=user_machine runs on the user's real computer); stdin closed, stdout/stderr merged — silence noise (curl -s, 2>/dev/null) and print failure states too since silence means quiet.
- Check (command + schedule): fresh shell per tick; must exit within 60s (no loop, sleep, --watch). Empty/whitespace output is quiet regardless of exit code; any output wakes you with output and exit code, except output identical to the last event is skipped until an empty tick intervenes (print run/commit IDs, not timestamps). Exit 126/127, timeout, or >1 MiB fail the check; 5 in a row end the monitor and notify you.
- Stream: filter to waking lines only, and line-buffer every pipe stage (grep --line-buffered, awk with fflush(), sed -u; never end with head).`

// outputDescription is the MonitorOutput tool's contract.
const outputDescription = `Reads skipped or truncated output from a stream monitor by byte offset (from its notice), without waiting for new output. Returns {from, to, text}.`
