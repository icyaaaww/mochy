package data

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// monitors is the table on h: a Tx for Bind, which writes, or a read
// snapshot for ReadBind, which hands out only the reads.
type monitors struct{ h store.Snapshot }

var _ app.Repo = monitors{}

func (r monitors) q() query.Q { return query.Of(r.h) }

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("monitor: %s: %w", what, err)
}

const cols = `id, owner, branch, tree, root_branch, root_tree, create_exec, description, prompt,
	at, COALESCE(interval_ms, 0), anchor, recurring, expires_at, cron, time_zone,
	command, world_provider, world_handle, machine, world_key, world_id, world_incarnation,
	end_reason, ended_at, closed, next_at, last_tick_at, fires, check_errors, last_event_hash,
	last_checked_at, last_fired_at, last_error, created_at, stream_offset`

// nullTime is the column value of t: NULL for the zero time.
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func timeOf(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

func scan(row interface{ Scan(...any) error }) (domain.Monitor, error) {
	var (
		m                                                   domain.Monitor
		id, owner, branch, tree, rootBranch, rootTree, exec string
		machine, worldKey, endReason, zone                  string
		intervalMS, fires, checkErrors                      int64
		at, anchor, endedAt, lastTick, checked, fired       *time.Time
	)
	err := row.Scan(&id, &owner, &branch, &tree, &rootBranch, &rootTree, &exec, &m.Description, &m.Prompt,
		&at, &intervalMS, &anchor, &m.Recurring, &m.ExpiresAt, &m.Cron, &zone,
		&m.Command, &m.World.Provider, &m.World.Handle, &machine, &worldKey, &m.WorldID, &m.ContainerHandle,
		&endReason, &endedAt, &m.Closed, &m.NextAt, &lastTick, &fires, &checkErrors, &m.LastEventHash,
		&checked, &fired, &m.LastError, &m.CreatedAt, &m.StreamOffset)
	if err != nil {
		return domain.Monitor{}, err
	}
	m.ID, m.Owner, m.Branch, m.Tree = domain.ID(id), kernel.OwnerID(owner), kernel.BranchID(branch), kernel.TreeID(tree)
	m.RootBranch, m.RootTree, m.CreateExec = kernel.BranchID(rootBranch), kernel.TreeID(rootTree), kernel.ExecID(exec)
	m.At, m.Interval, m.Anchor = timeOf(at), time.Duration(intervalMS)*time.Millisecond, timeOf(anchor)
	m.Machine, m.WorldKey, m.EndReason = kernel.MachineID(machine), execenv.WorldKey(worldKey), domain.EndReason(endReason)
	m.EndedAt, m.LastTickAt, m.LastCheckedAt, m.LastFiredAt = timeOf(endedAt), timeOf(lastTick), timeOf(checked), timeOf(fired)
	m.Fires, m.CheckErrors = int(fires), int(checkErrors)
	if m.Cron != "" {
		// Admission stored a name the binaries' tzdata carries; one that
		// does not load here is kept by name, and its tick ends the monitor
		// failed and logs why (domain.Monitor.Unreadable).
		if m.Zone, err = identitydomain.LoadTimeZone(zone); err != nil {
			m.ZoneUnloaded = zone
		}
	}
	return m, nil
}

func (r monitors) one(what, where string, args ...any) (domain.Monitor, error) {
	m, err := scan(r.q().QueryRow(`SELECT `+cols+` FROM monitors WHERE `+where, args...))
	return m, wrap(what, err)
}

func (r monitors) Insert(m domain.Monitor) error {
	var interval any
	if m.Interval != 0 {
		interval = m.Interval.Milliseconds()
	}
	_, err := r.q().Exec(`INSERT INTO monitors (id, owner, branch, tree, root_branch, root_tree, create_exec, description, prompt,
	at, interval_ms, anchor, recurring, expires_at, cron, time_zone, command, world_provider, world_handle, machine, world_key, world_id, world_incarnation,
	end_reason, ended_at, closed, next_at, last_tick_at, fires, check_errors, last_event_hash,
	last_checked_at, last_fired_at, last_error, created_at, stream_offset)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(m.ID), string(m.Owner), string(m.Branch), string(m.Tree), string(m.RootBranch), string(m.RootTree),
		string(m.CreateExec), m.Description, m.Prompt,
		nullTime(m.At), interval, nullTime(m.Anchor), m.Recurring, m.ExpiresAt, m.Cron, m.ZoneName(),
		m.Command, m.World.Provider, m.World.Handle, string(m.Machine), string(m.WorldKey), m.WorldID, m.ContainerHandle,
		string(m.EndReason), nullTime(m.EndedAt), false, m.NextAt, nullTime(m.LastTickAt), int64(m.Fires), int64(m.CheckErrors),
		m.LastEventHash, nullTime(m.LastCheckedAt), nullTime(m.LastFiredAt), m.LastError, m.CreatedAt, m.StreamOffset)
	return wrap("insert", err)
}

func (r monitors) ByExec(exec kernel.ExecID) (domain.Monitor, error) {
	return r.one("read by call", `create_exec = ?`, string(exec))
}

func (r monitors) Get(id domain.ID) (domain.Monitor, error) {
	return r.one("read", `id = ?`, string(id))
}

// reach is r as a WHERE clause on owner and the tree or root tree.
func reach(r domain.Reach) (string, []any) {
	if r.Root {
		return `owner = ? AND root_tree = ?`, []any{string(r.Owner), string(r.Tree)}
	}
	return `owner = ? AND tree = ?`, []any{string(r.Owner), string(r.Tree)}
}

func (r monitors) List(rc domain.Reach, endedSince time.Time, endedMax int) ([]domain.Monitor, error) {
	where, args := reach(rc)
	active, err := r.list(`SELECT `+cols+` FROM monitors WHERE `+where+` AND ended_at IS NULL ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	ended, err := r.list(`SELECT `+cols+` FROM monitors WHERE `+where+` AND ended_at >= ? ORDER BY ended_at DESC, id LIMIT ?`,
		append(args, endedSince, int64(endedMax))...)
	if err != nil {
		return nil, err
	}
	return append(active, ended...), nil
}

func (r monitors) list(sql string, args ...any) ([]domain.Monitor, error) {
	rows, err := r.q().Query(sql, args...)
	if err != nil {
		return nil, wrap("list", err)
	}
	defer rows.Close()
	var out []domain.Monitor
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, wrap("list", err)
		}
		out = append(out, m)
	}
	return out, wrap("list", rows.Err())
}

func (r monitors) CountActive(owner kernel.OwnerID, rootTree kernel.TreeID) (int, error) {
	var n int64
	err := r.q().QueryRow(`SELECT count(*) FROM monitors WHERE owner = ? AND root_tree = ? AND ended_at IS NULL`,
		string(owner), string(rootTree)).Scan(&n)
	return int(n), wrap("count active", err)
}

func (r monitors) Advance(m, from domain.Monitor) (bool, error) {
	res, err := r.q().Exec(`UPDATE monitors SET next_at = ?, last_tick_at = ?, end_reason = ?, ended_at = ?,
	fires = ?, check_errors = ?, last_event_hash = ?, last_checked_at = ?, last_fired_at = ?, last_error = ?, stream_offset = ?
WHERE id = ? AND ended_at IS NULL AND next_at = ? AND stream_offset = ?`,
		m.NextAt, nullTime(m.LastTickAt), string(m.EndReason), nullTime(m.EndedAt),
		int64(m.Fires), int64(m.CheckErrors), m.LastEventHash, nullTime(m.LastCheckedAt), nullTime(m.LastFiredAt), m.LastError,
		m.StreamOffset, string(m.ID), from.NextAt, from.StreamOffset)
	return affected("advance", res, err)
}

func (r monitors) Stop(id domain.ID, rc domain.Reach, now time.Time) (domain.Monitor, bool, error) {
	where, args := reach(rc)
	res, err := r.q().Exec(`UPDATE monitors SET end_reason = ?, ended_at = ? WHERE id = ? AND `+where+` AND ended_at IS NULL`,
		append([]any{string(domain.EndCancelled), now, string(id)}, args...)...)
	stopped, err := affected("stop", res, err)
	if err != nil {
		return domain.Monitor{}, false, err
	}
	m, err := r.one("read stopped", `id = ? AND `+where, append([]any{string(id)}, args...)...)
	return m, stopped, err
}

func (r monitors) End(id domain.ID, reason domain.EndReason, now time.Time) (domain.Monitor, bool, error) {
	res, err := r.q().Exec(`UPDATE monitors SET end_reason = ?, ended_at = ? WHERE id = ? AND ended_at IS NULL`,
		string(reason), now, string(id))
	ended, err := affected("end", res, err)
	if err != nil {
		return domain.Monitor{}, false, err
	}
	m, err := r.Get(id)
	return m, ended, err
}

func (r monitors) MarkClosed(id domain.ID) error {
	_, err := r.q().Exec(`UPDATE monitors SET closed = ? WHERE id = ?`, true, string(id))
	return wrap("mark closed", err)
}

func (r monitors) PurgeEnded(before time.Time, limit int) (int, error) {
	res, err := r.q().Exec(`DELETE FROM monitors WHERE id IN
	(SELECT id FROM monitors WHERE closed AND ended_at < ? LIMIT ?)`, before, int64(limit))
	if err != nil {
		return 0, wrap("purge ended", err)
	}
	n, err := res.RowsAffected()
	return int(n), wrap("purge ended", err)
}

// BackfillWorldID fills world_id and/or world_incarnation on an active
// (ended_at IS NULL) monitor when currently empty. Already-populated or ended
// monitors are left untouched and report updated=false.
func (r monitors) BackfillWorldID(id domain.ID, worldID, containerHandle string) (bool, error) {
	if worldID == "" && containerHandle == "" {
		return false, nil
	}
	res, err := r.q().Exec(`UPDATE monitors
SET world_id = CASE WHEN world_id = '' AND ? <> '' THEN ? ELSE world_id END,
	world_incarnation = CASE WHEN world_incarnation = '' AND ? <> '' THEN ? ELSE world_incarnation END
WHERE id = ? AND ended_at IS NULL AND ((world_id = '' AND ? <> '') OR (world_incarnation = '' AND ? <> ''))`,
		worldID, worldID, containerHandle, containerHandle, string(id), worldID, containerHandle)
	return affected("backfill world id", res, err)
}

// BackfillWorldID fills world_id and/or world_incarnation on monitor id inside tx.
func BackfillWorldID(tx store.Tx, id domain.ID, worldID, containerHandle string) (bool, error) {
	return monitors{h: tx}.BackfillWorldID(id, worldID, containerHandle)
}

// ListUnpinnedSandbox returns active command-bearing sandbox monitors whose
// world_id has not yet been backfilled.
func ListUnpinnedSandbox(h store.Snapshot) ([]domain.Monitor, error) {
	return monitors{h: h}.list(`SELECT ` + cols + ` FROM monitors WHERE ended_at IS NULL AND command <> '' AND machine = '' AND world_id = '' ORDER BY created_at, id`)
}

// affected is whether an update keyed on one row changed it: 0 rows is a
// business outcome (the row moved on first), not an error.
func affected(what string, res query.Result, err error) (bool, error) {
	if err != nil {
		return false, wrap(what, err)
	}
	n, err := res.RowsAffected()
	return n == 1, wrap(what, err)
}
