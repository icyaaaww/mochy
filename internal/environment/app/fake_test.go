//go:build darwin || linux

package app

import (
	"context"
	"fmt"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/fake"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

type row struct {
	snap    domain.BranchEnvSnapshot
	version int64
}

// memBranches is an in-memory BranchEnvRepo. conflicts makes that many next
// writes fail with store.ErrVersionConflict, as if another writer won.
type memBranches struct {
	mu        sync.Mutex
	rows      map[kernel.BranchID]row
	applied   map[domain.ApprovalRef]bool
	conflicts int
	saves     int
}

func newMemBranches() *memBranches {
	return &memBranches{rows: map[kernel.BranchID]row{}, applied: map[domain.ApprovalRef]bool{}}
}

func (m *memBranches) Get(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[b]
	if !ok {
		return nil, 0, fmt.Errorf("branch %s: %w", b, store.ErrNotFound)
	}
	return domain.RestoreBranchEnv(r.snap), r.version, nil
}

func (m *memBranches) Save(ctx context.Context, e *domain.BranchEnv, expected int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.save(e, expected)
}

func (m *memBranches) save(e *domain.BranchEnv, expected int64) (int64, error) {
	if m.conflicts > 0 {
		m.conflicts--
		return 0, store.ErrVersionConflict
	}
	if m.rows[e.Branch()].version != expected {
		return 0, store.ErrVersionConflict
	}
	m.saves++
	m.rows[e.Branch()] = row{snap: e.Snapshot(), version: expected + 1}
	return expected + 1, nil
}

func (m *memBranches) ApplyApproval(ctx context.Context, e *domain.BranchEnv, expected int64, ref domain.ApprovalRef) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.applied[ref] {
		return 0, ErrAlreadyApplied
	}
	v, err := m.save(e, expected)
	if err == nil {
		m.applied[ref] = true
	}
	return v, err
}

func (m *memBranches) snap(t *testing.T, b kernel.BranchID) domain.BranchEnvSnapshot {
	t.Helper()
	e, _, err := m.Get(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	return e.Snapshot()
}

// fixedClock stands still at now; the use cases only read Now, so the
// embedded nil Clock is never called.
type fixedClock struct {
	kernel.Clock
	now time.Time
}

func (c fixedClock) Now() time.Time { return c.now }

// memTx runs fn on the one in-memory state; its Binder returns r.
type memTx struct{ r Repos }

type memHandle struct{ store.TxSeal }

func (memHandle) OnCommit(func())       {}
func (memHandle) Done() <-chan struct{} { return nil }

func (a memTx) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, _ ...store.TxOption) error {
	return fn(ctx, memHandle{})
}

func (a memTx) bind(store.Tx) Repos { return a.r }

type fakeMachines map[kernel.MachineID]domain.MachineInfo

// machineOf is machine's aggregate for i; a revoked one was revoked at
// some instant.
func machineOf(i domain.MachineInfo) *machinedomain.Machine {
	s := machinedomain.MachineSnapshot{ID: i.Machine, Owner: i.Owner}
	if i.Revoked {
		s.RevokedAt = time.Unix(1, 0)
	}
	return machinedomain.RestoreMachine(s)
}

func (f fakeMachines) Machine(ctx context.Context, m kernel.MachineID) (*machinedomain.Machine, error) {
	i, ok := f[m]
	if !ok {
		return nil, fmt.Errorf("machine %s: %w", m, store.ErrNotFound)
	}
	return machineOf(i), nil
}

func (f fakeMachines) OwnedMachines(ctx context.Context, o kernel.OwnerID) ([]*machinedomain.Machine, error) {
	var out []*machinedomain.Machine
	for _, i := range f {
		if i.Owner == o {
			out = append(out, machineOf(i))
		}
	}
	return out, nil
}

type approval struct {
	ref   inboxdomain.ApprovalRef
	state inboxdomain.ApprovalStatus
}

type fakeApprovals map[domain.ApprovalSubject]approval

func (f fakeApprovals) LatestApproval(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, subject string) (inboxdomain.ApprovalRef, inboxdomain.ApprovalState, error) {
	a := f[domain.ApprovalSubject{Owner: o, Branch: b, Machine: kernel.MachineID(subject)}]
	return a.ref, inboxdomain.ApprovalState{Status: a.state}, nil
}

// countingProvisioner counts Ensure calls; gone makes Ensure report the
// machine revoked.
type countingProvisioner struct {
	execenv.Provisioner
	mu      sync.Mutex
	ensures int
	gone    bool
}

func (p *countingProvisioner) Ensure(ctx context.Context, key execenv.WorldKey, spec execenv.Spec) (execenv.Ref, error) {
	p.mu.Lock()
	p.ensures++
	gone := p.gone
	p.mu.Unlock()
	if gone {
		return execenv.Ref{}, execenv.ErrNotFound
	}
	return p.Provisioner.Ensure(ctx, key, spec)
}

// harnessStatus is MachineStatus over the harness's machines, all online
// unless offline names them; a revoked one reads revoked.
type harnessStatus struct {
	machines fakeMachines
	offline  map[kernel.MachineID]bool
}

func (s harnessStatus) GetStatus(_ context.Context, o kernel.OwnerID, id kernel.MachineID) (machinedomain.StatusView, error) {
	i, ok := s.machines[id]
	if !ok || o == "" || i.Owner != o {
		return machinedomain.StatusView{}, machinedomain.ErrNotOwner
	}
	v := machinedomain.StatusView{ID: id, Owner: o, Name: string(id), Presence: machinedomain.PresenceOnline}
	switch {
	case i.Revoked:
		v.Presence = machinedomain.PresenceRevoked
	case s.offline[id]:
		v.Presence = machinedomain.PresenceOffline
	}
	return v, nil
}

func (s harnessStatus) ListMachines(context.Context, kernel.Principal) ([]machinedomain.StatusView, error) {
	return nil, nil
}

type harness struct {
	branches  *memBranches
	machines  fakeMachines
	status    harnessStatus
	approvals fakeApprovals
	worlds    *countingProvisioner
	clock     fixedClock
	apply     *ApplyMountApproval
	resolve   *ResolveWorld
}

const (
	owner  kernel.OwnerID   = "o1"
	tree   kernel.TreeID    = "t1"
	root   kernel.BranchID  = "b1"
	laptop kernel.MachineID = "m1"
)

var me = kernel.Principal{Owner: owner}

// newHarness has branch b1 of o1 with no focus and o1's one paired machine m1.
func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		branches:  newMemBranches(),
		machines:  fakeMachines{laptop: {Machine: laptop, Owner: owner}},
		approvals: fakeApprovals{},
		worlds:    &countingProvisioner{Provisioner: fake.NewBackend(t.TempDir()).New()},
		clock:     fixedClock{now: t0},
	}
	r := Repos{Branches: h.branches}
	h.status = harnessStatus{machines: h.machines, offline: map[kernel.MachineID]bool{}}
	h.apply = NewApplyMountApproval(h.status, h.machines, memTx{r}, memTx{r}.bind, h.clock)
	var err error
	h.resolve, err = NewResolveWorld(r, Worlds{MachineProvider: h.worlds}, SandboxPlan{}, h.machines, h.status, h.approvals, h.apply)
	if err != nil {
		t.Fatal(err)
	}
	if err := InheritFocus(context.Background(), h.branches, owner, tree, "", root); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) approve(b kernel.BranchID, m kernel.MachineID, state inboxdomain.ApprovalStatus) domain.ApprovalRef {
	ref := domain.ApprovalRef{Run: "r1", ToolCallID: "call-" + string(b) + "-" + string(m)}
	h.approvals[domain.ApprovalSubject{Owner: owner, Branch: b, Machine: m}] = approval{
		ref: inboxdomain.ApprovalRef{Question: inboxdomain.QuestionID("q-" + ref.ToolCallID), Run: ref.Run, ToolCallID: ref.ToolCallID}, state: state}
	return ref
}

func (h *harness) settle(b kernel.BranchID, m kernel.MachineID) MountSettle {
	return MountSettle{Ref: h.approve(b, m, inboxdomain.ApprovalApproved), Owner: owner, Branch: b, Machine: m}
}
