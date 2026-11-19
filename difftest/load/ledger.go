package load

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// UsageRow is one usage_records row: one upstream request actually sent.
type UsageRow struct {
	Request, Tree, Branch, LeaseKey string
	LeaseGen                        int64
	Status                          string
	Known                           bool
	Input, Output                   int64
}

// Rollup is the counters of a usage view: requests by status and the
// tokens of those whose usage is known.
type Rollup struct {
	Open, Interrupted, Completed, Failed, Cancelled int64
	Input, Output                                   int64
}

// Ledger is what the database holds after a run: the usage rows in the
// order they began, the views summed per tree and over all owners and
// hours, each lease key's last generation, and the run executions.
type Ledger struct {
	Usage    []UsageRow
	Trees    map[string]Rollup
	Hours    Rollup
	Leases   map[string]int64
	Runs     int // run executions
	Unended  int // of those, not ended
	GenFalls []string
}

// Charge is the tokens one scripted reply reports.
type Charge struct{ Input, Output int64 }

// Plan is the charges the fake upstream was scripted to report, by the
// branch each is charged to.
type Plan map[string][]Charge

// ReadLedger reads the ledger of the database dsn names. Call it once no
// server writes any more.
func ReadLedger(ctx context.Context, dsn string) (Ledger, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return Ledger{}, fmt.Errorf("load: ledger: %w", err)
	}
	defer conn.Close(ctx)
	l := Ledger{Trees: map[string]Rollup{}}
	if l.Usage, err = readUsage(ctx, conn); err != nil {
		return Ledger{}, err
	}
	if l.Trees, err = readTrees(ctx, conn); err != nil {
		return Ledger{}, err
	}
	if l.Hours, err = readRollup(ctx, conn, `usage_owner_hourly`, ``); err != nil {
		return Ledger{}, err
	}
	if l.Leases, err = readLeases(ctx, conn); err != nil {
		return Ledger{}, err
	}
	err = conn.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE state NOT IN ('ended', 'delivered'))
		FROM execution_executions WHERE kind = 'run'`).Scan(&l.Runs, &l.Unended)
	if err != nil {
		return Ledger{}, fmt.Errorf("load: ledger: runs: %w", err)
	}
	return l, nil
}

func readUsage(ctx context.Context, conn *pgx.Conn) ([]UsageRow, error) {
	rs, err := conn.Query(ctx, `SELECT request_id, tree_id, branch_id, lease_key, lease_gen, status, known, input, output
		FROM usage_records ORDER BY started_at, request_id`)
	if err != nil {
		return nil, fmt.Errorf("load: ledger: usage: %w", err)
	}
	defer rs.Close()
	var out []UsageRow
	for rs.Next() {
		var r UsageRow
		if err := rs.Scan(&r.Request, &r.Tree, &r.Branch, &r.LeaseKey, &r.LeaseGen, &r.Status, &r.Known, &r.Input, &r.Output); err != nil {
			return nil, fmt.Errorf("load: ledger: usage: %w", err)
		}
		out = append(out, r)
	}
	return out, rs.Err()
}

// rollupCols sums the counters of a view table over the rows its filter
// keeps.
const rollupCols = `coalesce(sum(n_open), 0)::bigint, coalesce(sum(n_interrupted), 0)::bigint,
	coalesce(sum(n_completed), 0)::bigint, coalesce(sum(n_failed), 0)::bigint, coalesce(sum(n_cancelled), 0)::bigint,
	coalesce(sum(input), 0)::bigint, coalesce(sum(output), 0)::bigint`

func (r *Rollup) dest() []any {
	return []any{&r.Open, &r.Interrupted, &r.Completed, &r.Failed, &r.Cancelled, &r.Input, &r.Output}
}

func readRollup(ctx context.Context, conn *pgx.Conn, table, where string) (Rollup, error) {
	var r Rollup
	if err := conn.QueryRow(ctx, `SELECT `+rollupCols+` FROM `+table+` `+where).Scan(r.dest()...); err != nil {
		return Rollup{}, fmt.Errorf("load: ledger: %s: %w", table, err)
	}
	return r, nil
}

func readTrees(ctx context.Context, conn *pgx.Conn) (map[string]Rollup, error) {
	rs, err := conn.Query(ctx, `SELECT tree_id, `+rollupCols+` FROM usage_tree GROUP BY tree_id`)
	if err != nil {
		return nil, fmt.Errorf("load: ledger: usage_tree: %w", err)
	}
	defer rs.Close()
	out := map[string]Rollup{}
	for rs.Next() {
		var tree string
		var r Rollup
		if err := rs.Scan(append([]any{&tree}, r.dest()...)...); err != nil {
			return nil, fmt.Errorf("load: ledger: usage_tree: %w", err)
		}
		out[tree] = r
	}
	return out, rs.Err()
}

// readLeases reads every lease key's generation.
func readLeases(ctx context.Context, conn *pgx.Conn) (map[string]int64, error) {
	rs, err := conn.Query(ctx, `SELECT key, gen FROM store_leases`)
	if err != nil {
		return nil, fmt.Errorf("load: leases: %w", err)
	}
	defer rs.Close()
	out := map[string]int64{}
	for rs.Next() {
		var k string
		var g int64
		if err := rs.Scan(&k, &g); err != nil {
			return nil, fmt.Errorf("load: leases: %w", err)
		}
		out[k] = g
	}
	return out, rs.Err()
}

// CheckLedger lists what the ledger gets wrong about the plan: a charge
// that is missing, doubled or another reply's, a request that did not
// complete, a view that does not add up to the requests, and a lease
// generation that went back.
func CheckLedger(plan Plan, l Ledger) []string {
	var out []string
	out = append(out, checkStatus(l.Usage)...)
	out = append(out, checkCharges(plan, l.Usage)...)
	out = append(out, checkRollups(l)...)
	out = append(out, checkGens(l)...)
	if l.Unended > 0 {
		out = append(out, fmt.Sprintf("%d of %d runs never ended", l.Unended, l.Runs))
	}
	return out
}

func checkStatus(rows []UsageRow) []string {
	by := map[string]int{}
	for _, r := range rows {
		switch {
		case r.Status != "completed":
			by[r.Status]++
		case !r.Known:
			by["completed without usage"]++
		}
	}
	var out []string
	for _, s := range sortedKeys(by) {
		out = append(out, fmt.Sprintf("%d usage rows %s, not completed with usage", by[s], s))
	}
	return out
}

// checkCharges compares each branch's charges with the replies scripted for
// it, as multisets: the order two concurrent requests began in is not one.
func checkCharges(plan Plan, rows []UsageRow) []string {
	got := map[string][]Charge{}
	for _, r := range rows {
		got[r.Branch] = append(got[r.Branch], Charge{r.Input, r.Output})
	}
	var out []string
	for _, b := range sortedKeys(got) {
		if _, ok := plan[b]; !ok {
			out = append(out, fmt.Sprintf("branch %s: %d usage rows, no session has this branch", b, len(got[b])))
		}
	}
	for _, b := range sortedKeys(plan) {
		missing, extra := diffCharges(plan[b], got[b])
		if len(missing)+len(extra) > 0 {
			out = append(out, fmt.Sprintf("branch %s: %d charges scripted, %d in the ledger; missing %v, extra %v",
				b, len(plan[b]), len(got[b]), missing, extra))
		}
	}
	return capped(out, 8)
}

// diffCharges is what want has that got lacks, and what got has that want
// lacks, counting repeats.
func diffCharges(want, got []Charge) (missing, extra []Charge) {
	order := func(a, b Charge) int { return cmp.Or(cmp.Compare(a.Input, b.Input), cmp.Compare(a.Output, b.Output)) }
	want, got = slices.SortedFunc(slices.Values(want), order), slices.SortedFunc(slices.Values(got), order)
	i, j := 0, 0
	for i < len(want) || j < len(got) {
		switch {
		case j == len(got) || i < len(want) && order(want[i], got[j]) < 0:
			missing, i = append(missing, want[i]), i+1
		case i == len(want) || order(want[i], got[j]) > 0:
			extra, j = append(extra, got[j]), j+1
		default:
			i, j = i+1, j+1
		}
	}
	return missing, extra
}

// checkRollups holds each view to the rows it sums: a request counted
// twice, or not at all, shows as a view away from its rows.
func checkRollups(l Ledger) []string {
	perTree := map[string][]UsageRow{}
	for _, r := range l.Usage {
		perTree[r.Tree] = append(perTree[r.Tree], r)
	}
	trees := map[string]bool{}
	for t := range perTree {
		trees[t] = true
	}
	for t := range l.Trees {
		trees[t] = true
	}
	var out []string
	for _, t := range sortedKeys(trees) {
		if want, got := sumRows(perTree[t]), l.Trees[t]; want != got {
			out = append(out, fmt.Sprintf("usage_tree %s: the rows add up to %+v, the view holds %+v", t, want, got))
		}
	}
	out = capped(out, 8)
	if want := sumRows(l.Usage); want != l.Hours {
		out = append(out, fmt.Sprintf("usage_owner_hourly: the rows add up to %+v, the view holds %+v", want, l.Hours))
	}
	return out
}

func sumRows(rows []UsageRow) Rollup {
	var r Rollup
	for _, x := range rows {
		switch x.Status {
		case "open":
			r.Open++
		case "interrupted":
			r.Interrupted++
		case "completed":
			r.Completed++
		case "failed":
			r.Failed++
		case "cancelled":
			r.Cancelled++
		}
		if x.Known {
			r.Input, r.Output = r.Input+x.Input, r.Output+x.Output
		}
	}
	return r
}

// checkGens holds the attempts to their lease: for one key, a request that
// began later ran under a generation no lower, and the key's row has not
// fallen below one an attempt ran under.
func checkGens(l Ledger) []string {
	var rows []string
	high := map[string]int64{}
	for _, r := range l.Usage {
		if h, ok := high[r.LeaseKey]; ok && r.LeaseGen < h {
			rows = append(rows, fmt.Sprintf("lease %s: request %s ran under gen %d after one under gen %d", r.LeaseKey, r.Request, r.LeaseGen, h))
		}
		high[r.LeaseKey] = max(high[r.LeaseKey], r.LeaseGen)
	}
	for _, k := range sortedKeys(high) {
		if g, ok := l.Leases[k]; ok && g < high[k] {
			rows = append(rows, fmt.Sprintf("lease %s: the row is at gen %d, below gen %d an attempt ran under", k, g, high[k]))
		}
	}
	// Each kind is capped on its own: the sampler's falls can be many, and
	// must not hide what the rows say.
	return append(capped(l.GenFalls, 4), capped(rows, 4)...)
}

// Gens follows each lease key's generation over successive reads of
// store_leases. A key that is absent from a read was forgotten; if it
// returns, its generation starts over and is not a fall.
type Gens struct {
	last  map[string]int64
	Falls []string
}

// Observe takes one read of every key's generation.
func (g *Gens) Observe(read map[string]int64) {
	if g.last == nil {
		g.last = map[string]int64{}
	}
	for k := range g.last {
		if _, ok := read[k]; !ok {
			delete(g.last, k)
		}
	}
	for _, k := range sortedKeys(read) {
		if old, ok := g.last[k]; ok && read[k] < old {
			g.Falls = append(g.Falls, fmt.Sprintf("lease %s: gen fell from %d to %d", k, old, read[k]))
		}
		g.last[k] = read[k]
	}
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	})
}

// capped keeps the first n lines and counts the rest.
func capped(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}
	return append(lines[:n:n], fmt.Sprintf("... and %d more", len(lines)-n))
}
