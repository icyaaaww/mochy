package app_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/testkit"
)

// paired seeds a machine paired to alice and returns it with its key.
func (w *world) paired(s *app.Service) (kernel.MachineID, ed25519.PrivateKey) {
	w.t.Helper()
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize))
	pub := domain.PublicKey(priv.Public().(ed25519.PublicKey))
	m := domain.NewPairedMachine(domain.MachinePaired{
		Owner: "alice", MachineID: "mpaired", PublicKey: pub, Fingerprint: domain.FingerprintOf(pub), Name: "box",
	})
	if w.sql != nil {
		w.sql.tx(func(tx app.Tx) error { return tx.CreateMachine(m) })
		return m.ID(), priv
	}
	err := procAtomic{s: w.store, proc: "seed"}.Do(context.Background(), func(tx app.Tx) error { return tx.CreateMachine(m) })
	if err != nil {
		w.t.Fatal(err)
	}
	return m.ID(), priv
}

func wsConnect(s *app.Service, c *conn, id kernel.MachineID, priv ed25519.PrivateKey) (domain.Epoch, error) {
	n := domain.Nonce{Value: []byte("nonce"), ExpiresAt: t0.Add(time.Minute)}
	hello := domain.HelloFrame{Machine: id, Version: v1, Capabilities: allCaps}
	sig := ed25519.Sign(priv, domain.HelloSigningBytes(n.Value, id, v1))
	return s.Connect(context.Background(), c, domain.TransportWS, n, hello, sig)
}

func TestRevokedMachineFailsCalls(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id, priv := w.paired(a)
	_, wrong, _ := ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{9}, 64)))
	if _, err := wsConnect(a, &conn{}, id, wrong); !errors.Is(err, domain.ErrBadSignature) {
		t.Fatalf("connect with wrong key: %v", err)
	}
	c := &conn{}
	if _, err := wsConnect(a, c, id, priv); err != nil {
		t.Fatal(err)
	}
	inflight := invokeAsync(a, execReq("c5", id))
	waitSent(t, c, 1)

	if err := a.RevokeMachine(context.Background(), kernel.Principal{Owner: "bob"}, id); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("revoke by bob: %v", err)
	}
	if err := a.RevokeMachine(context.Background(), alice, id); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-inflight:
		if r.err != nil || r.end == nil || *r.end != domain.Lost() {
			t.Fatalf("in-flight call %+v", r)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("the revoke did not end the call in flight")
	}
	if _, _, _, closed := c.snapshot(); closed != app.CloseRevoked {
		t.Fatalf("connection closed with %v", closed)
	}
	if _, _, err := collect(a.Invoke(context.Background(), execReq("c6", id))); !errors.Is(err, domain.ErrMachineRevoked) {
		t.Fatalf("invoke after revoke: %v", err)
	}
	if _, err := wsConnect(a, &conn{}, id, priv); !errors.Is(err, domain.ErrMachineRevoked) {
		t.Fatalf("reconnect after revoke: %v", err)
	}
	if err := a.RevokeMachine(context.Background(), alice, id); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	st, err := a.GetStatus(context.Background(), "alice", id)
	if err != nil || st.Presence != domain.PresenceRevoked {
		t.Fatalf("status %+v %v", st, err)
	}
}

// A deferred order still waiting for its machine when the machine is revoked
// ends failed as revoked and is never sent; the sweep deletes it once its
// end and its deadline are a retention behind, like any other ended call.
func TestRevokeSettlesDeferredOrders(t *testing.T) { onEngines(t, testRevokeSettlesDeferredOrders) }

func testRevokeSettlesDeferredOrders(t *testing.T, w *world) {
	ctx := context.Background()
	a := w.process("pa")
	id, priv := w.paired(a)
	c := &conn{}
	epoch, err := wsConnect(a, c, id, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Disconnect(ctx, id, epoch); err != nil {
		t.Fatal(err)
	}
	if err := a.Defer(ctx, "alice", id, "rel-revoked", domain.Op{Kind: "process.release", Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if st := w.call("rel-revoked").State(); st != domain.CallQueuedState {
		t.Fatalf("deferred order %v, want queued while the machine is offline", st)
	}
	if err := a.RevokeMachine(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	if call := w.call("rel-revoked"); !call.Ended() || call.Outcome() != domain.Failed(domain.FailureRevoked) {
		t.Fatalf("deferred order %+v after the revoke, want failed as revoked", call.Snapshot())
	}
	if _, err := wsConnect(a, &conn{}, id, priv); !errors.Is(err, domain.ErrMachineRevoked) {
		t.Fatalf("reconnect after revoke: %v", err)
	}
	if calls, _, _, _ := c.snapshot(); len(calls) != 0 {
		t.Fatalf("the revoked machine was sent %+v", calls)
	}
	// A purge waits for the order's own deadline too, a week out.
	w.clock.Set(t0.Add(domain.DeferredTTL + domain.CallRetention))
	if err := a.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.reader().GetCall(ctx, "rel-revoked"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("the settled order after the retention: %v", err)
	}
}

func TestLocalMachineRules(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	if again := w.local(a); again != id {
		t.Fatalf("register not idempotent: %s vs %s", again, id)
	}
	if err := a.RevokeMachine(context.Background(), alice, id); !errors.Is(err, domain.ErrLocalMachineImmutable) {
		t.Fatalf("revoke local: %v", err)
	}
	_, err := a.Connect(context.Background(), &conn{}, domain.TransportWS, domain.Nonce{}, domain.HelloFrame{Machine: id, Version: v1}, nil)
	if !errors.Is(err, domain.ErrTransportMismatch) {
		t.Fatalf("local over ws: %v", err)
	}
	if _, err := a.GetStatus(context.Background(), "bob", id); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("status for bob: %v", err)
	}
	if err := a.RenameMachine(context.Background(), alice, id, "desk"); err != nil {
		t.Fatal(err)
	}
	list, err := a.ListMachines(context.Background(), alice)
	if err != nil || len(list) != 1 || list[0].Name != "desk" || list[0].Presence != domain.PresenceOffline {
		t.Fatalf("list %+v %v", list, err)
	}
}

// Ports TestAPI_IsolatesAccounts: one owner's list holds only their
// machines, and renaming another owner's machine is ErrNotOwner and
// changes nothing.
func TestAPIIsolatesAccounts(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	bob := kernel.Principal{Owner: "bob", Subject: "bob@example.com"}
	bobs, err := a.RegisterLocal(context.Background(), "bob", "install2", domain.Metadata{Hostname: "pc"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		p    kernel.Principal
		want kernel.MachineID
	}{{alice, id}, {bob, bobs}} {
		list, err := a.ListMachines(context.Background(), c.p)
		if err != nil || len(list) != 1 || list[0].ID != c.want {
			t.Fatalf("%s list %+v %v, want only %s", c.p.Owner, list, err, c.want)
		}
	}
	if err := a.RenameMachine(context.Background(), bob, id, "mine"); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("bob renames alice's machine: %v", err)
	}
	if list, _ := a.ListMachines(context.Background(), alice); list[0].Name == "mine" {
		t.Fatal("a refused rename changed the machine")
	}
}

// TestMachineReads: the pairing reads environment mounts with return a
// machine by id and only o's machines; an unknown id is ErrNotFound.
func TestMachineReads(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	ctx := context.Background()
	id := w.local(a)
	bobs, err := a.RegisterLocal(ctx, "bob", "install2", domain.Metadata{Hostname: "pc"})
	if err != nil {
		t.Fatal(err)
	}
	if m, err := a.Machine(ctx, id); err != nil || m.ID() != id || m.Owner() != "alice" {
		t.Fatalf("Machine(%s) = %v, %v; want alice's machine", id, m, err)
	}
	if _, err := a.Machine(ctx, "m_unknown"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown machine: %v, want ErrNotFound", err)
	}
	ms, err := a.OwnedMachines(ctx, "bob")
	if err != nil || len(ms) != 1 || ms[0].ID() != bobs {
		t.Fatalf("OwnedMachines(bob) = %v, %v; want only %s", ms, err, bobs)
	}
}

type hookReader struct {
	app.Reader
	onHolding func()
	onMachine func()
}

func (r *hookReader) Holding(ctx context.Context, id kernel.MachineID) (domain.Holding, error) {
	h, err := r.Reader.Holding(ctx, id)
	if r.onHolding != nil {
		fn := r.onHolding
		r.onHolding = nil
		fn()
	}
	return h, err
}

func (r *hookReader) GetMachine(ctx context.Context, id kernel.MachineID) (*domain.Machine, int64, error) {
	m, v, err := r.Reader.GetMachine(ctx, id)
	if r.onMachine != nil {
		fn := r.onMachine
		r.onMachine = nil
		fn()
	}
	return m, v, err
}

// OnMachineHint checks the lease holding before reading the machine row, so a
// concurrent RevokeMachine committed between the two reads still closes the
// connection as CloseRevoked rather than CloseSuperseded.
func TestOnMachineHintRevokedBetweenReads(t *testing.T) {
	for _, after := range []string{"holding", "machine"} {
		t.Run("revoke_after_"+after, func(t *testing.T) {
			w := newWorld(t)
			var hr *hookReader
			holder := w.service("holder", func(cfg *app.Config) {
				hr = &hookReader{Reader: cfg.Reader}
				cfg.Reader = hr
			})
			revoker := w.process("revoker")
			id, priv := w.paired(holder)
			c := &conn{}
			epoch, err := wsConnect(holder, c, id, priv)
			if err != nil {
				t.Fatal(err)
			}
			revoke := func() {
				if err := revoker.RevokeMachine(context.Background(), alice, id); err != nil {
					t.Errorf("RevokeMachine: %v", err)
				}
			}
			if after == "holding" {
				hr.onHolding = revoke
			} else {
				hr.onMachine = revoke
			}
			if err := holder.OnMachineHint(context.Background(), id, epoch); err != nil {
				t.Fatalf("OnMachineHint: %v", err)
			}
			// If revoke happened after both reads, a follow-up hint sees the revoked state.
			if _, _, _, closed := c.snapshot(); closed == 0 {
				if err := holder.OnMachineHint(context.Background(), id, epoch); err != nil {
					t.Fatalf("second OnMachineHint: %v", err)
				}
			}
			if _, _, _, closed := c.snapshot(); closed != app.CloseRevoked {
				t.Fatalf("close reason = %v, want %v", closed, app.CloseRevoked)
			}
		})
	}
}
