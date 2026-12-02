package loop_test

import (
	"context"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	conversationdata "github.com/mochyai/mochy/internal/conversation/data"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// mem is one branch b1 of tree t1, owned by o1, on a migrated store: the
// loop's writes, its history, inbox and tool streams are the real ones
// (D-r4-17). Settlements a test sets stand in for the inbox's
// questions and the child executions' results it reads.
type mem struct {
	t      *testing.T
	d      fx
	branch kernel.BranchID

	mu      sync.Mutex
	lease   kernel.LeaseRef
	items   map[string]inboxdomain.ItemID
	answers map[domain.CallKey]domain.Settlement
	results map[kernel.ExecID]domain.Settlement
	blobs   map[string]string
	// seeded is the head after the last Seed.
	seeded kernel.Seq
}

// newMem is a mem on a fresh store of the engine the test run selects: SQLite
// normally, PG when the test server's DSN is set, so the cases that open one
// store instead of taking both legs still meet PG's visibility and lock rules.
func newMem(t *testing.T) *mem {
	e := store.EngineSQLite
	if os.Getenv(matrix.DSNEnv) != "" {
		e = store.EnginePG
	}
	return newMemOf(t, e)
}

// The single-store harness opens the engine the test run selects: PG when the
// test server's DSN is set, SQLite otherwise.
func TestHarnessEngineFollowsTheDSN(t *testing.T) {
	t.Parallel()
	want := store.EngineSQLite
	if os.Getenv(matrix.DSNEnv) != "" {
		want = store.EnginePG
	}
	if got := newMem(t).d.DB.Engine(); got != want {
		t.Fatalf("harness store engine = %s, want %s", got, want)
	}
}

// newMemOf is a mem on a fresh store of engine e.
func newMemOf(t *testing.T, e store.Engine) *mem {
	t.Helper()
	db, err := matrix.OpenWith(e, nil)(t.Context(), matrix.Storage(t, e, migrations), migrations)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return newMemOn(t, db)
}

func newMemOn(t *testing.T, db store.DB) *mem {
	t.Helper()
	d := newFx(t, db)
	reg := wire.NewRegistry()
	if err := reg.Register("sig", wire.JSONCodec[string]()); err != nil {
		t.Fatal(err)
	}
	d.Conversation, d.Registry = conversationdata.New(db, reg), reg
	d.Stores.Conversation = convapp.NewService(d.Conversation.Bind, d.Conversation)
	m := &mem{t: t, d: d, branch: "b1", items: map[string]inboxdomain.ItemID{},
		answers: map[domain.CallKey]domain.Settlement{}, results: map[kernel.ExecID]domain.Settlement{},
		blobs: map[string]string{}}
	m.tx(func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		return convapp.NewOpenRoot().Do(ctx, m.conv(l), "o1", "t1", m.branch, time.Now())
	})
	// The run the tests drive by default: r1, a root. Another run takes
	// the branch with useRun (one active run per branch).
	m.startRun("rx1", "r1", "r1")
	return m
}

// useRun hands the branch to run, its root execution exec under root:
// any other run's live root on the branch ends first, as its run end
// would have, so the writer slot is free.
func (m *mem) useRun(exec kernel.ExecID, run, root kernel.RunID) {
	m.t.Helper()
	if alreadyStarted(m, exec) {
		return
	}
	m.tx(func(ctx context.Context, tx store.Tx, _ *actapp.Listing) error {
		_, err := query.Of(tx).Exec(`UPDATE execution_executions SET state = 'ended'
			WHERE branch = ? AND kind = 'run' AND id <> ?`, m.branch, string(exec))
		return err
	})
	m.startRun(exec, run, root)
}

func (m *mem) tx(fn func(ctx context.Context, tx store.Tx, l *actapp.Listing) error) {
	m.t.Helper()
	if err := m.stores().InTx(m.t.Context(), fn); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mem) conv(l *actapp.Listing) convapp.Repos {
	return m.d.Conversation.Bind(l.Tx(), convapp.Listed{List: l, Clock: m.d.Clock})
}

// stores are the loop's stores on m's database.
func (m *mem) stores() app.Stores { return m.d.Stores.Loop() }

// startRun starts run's root execution on the branch with its run.attempt
// item, as admission does; its stream is fenced by the branch's writer
// key, which the attempt's lease is a gen of.
func (m *mem) startRun(exec kernel.ExecID, run, root kernel.RunID) {
	m.t.Helper()
	if alreadyStarted(m, exec) {
		return
	}
	m.tx(func(ctx context.Context, tx store.Tx, _ *actapp.Listing) error {
		p, err := runapp.EncodeAttempt(runapp.AttemptPayload{Run: run, Exec: exec, Branch: m.branch})
		if err != nil {
			return err
		}
		item, _, err := m.d.Stores.Work.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: runapp.KindAttempt,
			Key: workdomain.DedupeKey(run), Payload: p})
		if err != nil {
			return err
		}
		_, _, err = m.d.Exec.StartIn(ctx, m.d.Exec.Unit(tx), execapp.StartCmd{ID: exec, Kind: execdomain.KindRun,
			Delivery: execdomain.Foreground, Work: workdomain.ItemID(item), Owner: "o1", Branch: m.branch, RootRun: root})
		return err
	})
}

func alreadyStarted(m *mem, exec kernel.ExecID) bool {
	var ok bool
	m.tx(func(ctx context.Context, tx store.Tx, _ *actapp.Listing) error {
		_, _, err := m.d.ExecStore.Bind(tx).Executions().Get(ctx, exec)
		ok = err == nil
		return nil
	})
	return ok
}

// TakeLease grants the next gen of the branch's writer lease, as work does
// when another process claims the attempt after this one died: the old
// gen's writer and exec keys go with its process.
func (m *mem) TakeLease() kernel.LeaseRef {
	m.t.Helper()
	var keys []string
	m.tx(func(_ context.Context, tx store.Tx, _ *actapp.Listing) error {
		rows, err := query.Of(tx).Query(`SELECT key FROM store_leases WHERE key = ? OR key LIKE 'exec:%'`, kernel.WriterKey(m.branch))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				return err
			}
			keys = append(keys, k)
		}
		return rows.Err()
	})
	var gone string
	for _, k := range keys {
		gone = storetest.Crash(m.t, m.d.DB, k)
	}
	// r1's run.attempt item is claimed as work claims it, taken over from
	// the dead holder after the first gen.
	it, _, err := m.d.Work.Get(m.t.Context(), workapp.RefKey(runapp.KindAttempt, workdomain.DedupeKey("r1")))
	if err != nil {
		m.t.Fatal(err)
	}
	if gone != "" {
		m.tx(func(_ context.Context, tx store.Tx, _ *actapp.Listing) error {
			_, err := query.Of(tx).Exec(`UPDATE work_items SET holder = ? WHERE id = ?`, gone, string(it.ID()))
			return err
		})
	}
	s, _ := itemKinds(runapp.KindAttempt)
	held, done := m.d.DB.Process().Hold(m.t.Context(), it.FenceKey())
	m.t.Cleanup(done)
	in, err := m.d.Work.Acquire(held, it.ID(), time.Now(), s)
	if err != nil {
		m.t.Fatal(err)
	}
	l := in.Lease
	m.mu.Lock()
	m.lease = l
	m.mu.Unlock()
	return l
}

// Seed appends committed nodes as history imported or written by earlier
// attempts, under the current writer lease, or the first one.
func (m *mem) Seed(ns ...msg.Node) {
	m.t.Helper()
	m.mu.Lock()
	l := m.lease
	m.mu.Unlock()
	if l.Gen == 0 {
		l = m.TakeLease()
	}
	h, err := m.d.Stores.Conversation.ReadMessages(m.t.Context(), m.branch)
	if err != nil {
		m.t.Fatal(err)
	}
	m.tx(func(ctx context.Context, _ store.Tx, li *actapp.Listing) error {
		var err error
		_, m.seeded, err = m.stores().AppendEntries(ctx, li, m.branch, h.View.Head, &l, app.NodeEntries(m.wireNodes(ns...)))
		return err
	})
}

// wireNodes is ns as history stores them, through the harness's registry.
func (m *mem) wireNodes(ns ...msg.Node) []wire.Node {
	m.t.Helper()
	out := make([]wire.Node, len(ns))
	for i, n := range ns {
		w, err := msg.ToWire(m.d.Registry, n)
		if err != nil {
			m.t.Fatal(err)
		}
		out[i] = w
	}
	return out
}

// History returns the raw ReadMessages result including ContextEpoch/Delta
// nodes and CAS tool snapshots.
func (m *mem) History() convapp.History {
	m.t.Helper()
	h, err := m.d.Stores.Conversation.ReadMessages(m.t.Context(), m.branch)
	if err != nil {
		m.t.Fatal(err)
	}
	return h
}

// RawNodes returns every committed wire.Node on the branch path including
// ContextEpoch and ContextDelta metadata nodes.
func (m *mem) RawNodes() []wire.Node {
	m.t.Helper()
	h := m.History()
	out := make([]wire.Node, len(h.View.Entries))
	for i, n := range h.View.Entries {
		out[i] = n.Entry.(wire.Node)
	}
	return out
}

// Nodes returns the committed conversation/message nodes (excluding internal
// ContextEpoch and ContextDelta metadata nodes).
func (m *mem) Nodes() []msg.Node {
	m.t.Helper()
	h := m.History()
	reg := wire.NewRegistry()
	if err := reg.Register("sig", wire.JSONCodec[string]()); err != nil {
		m.t.Fatal(err)
	}
	var out []msg.Node
	for _, n := range h.View.Entries {
		if n.Entry.(wire.Node).ContextEpoch != nil || n.Entry.(wire.Node).ContextDelta != nil {
			continue
		}
		mn, err := msg.FromWire(reg, n.Entry.(wire.Node))
		if err != nil {
			m.t.Fatal(err)
		}
		out = append(out, mn)
	}
	return out
}

// messagesOf is h's path as messages, read as a model would be shown it.
func messagesOf(t *testing.T, h convapp.History) []msg.Node {
	t.Helper()
	reg := wire.NewRegistry()
	if err := reg.Register("sig", wire.JSONCodec[string]()); err != nil {
		t.Fatal(err)
	}
	out := make([]msg.Node, len(h.View.Entries))
	for i, n := range h.View.Entries {
		m, err := msg.FromWire(reg, n.Entry.(wire.Node))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = m
	}
	return out
}

// refOf is where node id was committed on the timeline entries, the zero
// ref when it is not there.
func refOf(entries []wire.PathEntry, id kernel.NodeID) wire.NodeRef {
	for _, e := range entries {
		if n, ok := e.Entry.(wire.Node); ok && n.ID == id {
			return e.Ref
		}
	}
	return wire.NodeRef{}
}

// nodeIndex is the index of node id on the timeline entries, -1 for none.
func nodeIndex(entries []wire.PathEntry, id kernel.NodeID) int {
	return slices.IndexFunc(entries, func(e wire.PathEntry) bool {
		n, ok := e.Entry.(wire.Node)
		return ok && n.ID == id
	})
}
