package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// pairingService is process pa of w with pairing limits cfg.
func (w *world) pairingService(cfg app.PairingConfig) *app.Service {
	return w.service("pa", func(c *app.Config) { c.Pairing = cfg })
}

type daemonKey struct {
	pub  domain.PublicKey
	priv ed25519.PrivateKey
}

func newDaemonKey(t *testing.T) daemonKey {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return daemonKey{pub: domain.PublicKey(pub), priv: priv}
}

func (k daemonKey) sign(id domain.PairingID, action string) []byte {
	return ed25519.Sign(k.priv, domain.PairSigningBytes(id, action))
}

func start(t *testing.T, s *app.Service, k daemonKey) app.StartedPairing {
	t.Helper()
	sp, err := s.StartPairing(context.Background(), k.pub, domain.Metadata{Hostname: "box", OS: "darwin", Arch: "arm64", DaemonVersion: "0.7.0"}, "203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

var bob = kernel.Principal{Owner: "bob", Subject: "bob-sub"}

// The machine exists only once the daemon finalized, after the web user
// approved; the approval binds the owner, the account label and the name.
func TestPairingHappyPathCreatesMachineOnlyOnFinalize(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	ctx := context.Background()
	k := newDaemonKey(t)
	sp := start(t, s, k)
	if len(sp.Code) != 8 || len(sp.Token) != 64 || len(sp.ID) != 32 || !sp.ExpiresAt.Equal(t0.Add(domain.PairingTTL)) {
		t.Fatalf("started %+v", sp)
	}
	pv, err := s.PreviewPairing(ctx, alice, app.PairRef{Code: strings.ToLower(sp.Code.Display())})
	if err != nil || pv.Meta.Hostname != "box" || pv.Fingerprint != domain.FingerprintOf(k.pub) {
		t.Fatalf("preview %+v %v", pv, err)
	}
	if st, err := s.PollPairing(ctx, sp.ID, k.sign(sp.ID, domain.PairActionPoll)); err != nil || st.Approved {
		t.Fatalf("poll before approval %+v %v", st, err)
	}
	if ms, _ := s.ListMachines(ctx, alice); len(ms) != 0 {
		t.Fatalf("machines before finalize %+v", ms)
	}
	if err := s.ApprovePairing(ctx, alice, "alice@example.com", app.PairRef{Code: string(sp.Code)}, "Work"); err != nil {
		t.Fatal(err)
	}
	st, err := s.PollPairing(ctx, sp.ID, k.sign(sp.ID, domain.PairActionPoll))
	if err != nil || !st.Approved || st.Approver != "alice@example.com" || st.Name != "Work" || st.Via != domain.PairViaCode {
		t.Fatalf("poll after approval %+v %v", st, err)
	}
	w.clock.Set(w.clock.Now().Add(time.Minute))
	id, err := s.FinalizePairing(ctx, sp.ID, k.sign(sp.ID, domain.PairActionFinalize))
	if err != nil {
		t.Fatal(err)
	}
	ms, err := s.ListMachines(ctx, alice)
	if err != nil || len(ms) != 1 || ms[0].ID != id || ms[0].Name != "Work" || ms[0].Fingerprint != domain.FingerprintOf(k.pub) ||
		ms[0].Meta.Hostname != "box" || ms[0].Meta.Arch != "arm64" || !ms[0].CreatedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("machines %+v %v", ms, err)
	}
	if _, err := s.FinalizePairing(ctx, sp.ID, k.sign(sp.ID, domain.PairActionFinalize)); !errors.Is(err, app.ErrPairingNotFound) {
		t.Fatalf("second finalize: %v", err)
	}
}

// Finalizing before the approval is refused and leaves the pairing open.
func TestPairingFinalizeBeforeApprovalKeepsItOpen(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	k := newDaemonKey(t)
	sp := start(t, s, k)
	if _, err := s.FinalizePairing(context.Background(), sp.ID, k.sign(sp.ID, domain.PairActionFinalize)); !errors.Is(err, domain.ErrPairingNotApproved) {
		t.Fatalf("early finalize: %v", err)
	}
	if err := s.ApprovePairing(context.Background(), alice, "a", app.PairRef{Code: string(sp.Code)}, ""); err != nil {
		t.Fatalf("approve after an early finalize: %v", err)
	}
	if _, err := s.FinalizePairing(context.Background(), sp.ID, k.sign(sp.ID, domain.PairActionFinalize)); err != nil {
		t.Fatal(err)
	}
}

// A request signed by another key or for another action is refused and
// does not use the pairing up.
func TestPairingRejectsWrongSignatures(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	ctx := context.Background()
	k, other := newDaemonKey(t), newDaemonKey(t)
	sp := start(t, s, k)
	if err := s.ApprovePairing(ctx, alice, "a", app.PairRef{Code: string(sp.Code)}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PollPairing(ctx, sp.ID, other.sign(sp.ID, domain.PairActionPoll)); !errors.Is(err, app.ErrPairingSignature) {
		t.Fatalf("poll by another key: %v", err)
	}
	for name, sig := range map[string][]byte{"another key": other.sign(sp.ID, domain.PairActionFinalize), "a poll signature": k.sign(sp.ID, domain.PairActionPoll)} {
		if _, err := s.FinalizePairing(ctx, sp.ID, sig); !errors.Is(err, app.ErrPairingSignature) {
			t.Fatalf("finalize by %s: %v", name, err)
		}
	}
	if _, err := s.FinalizePairing(ctx, sp.ID, k.sign(sp.ID, domain.PairActionFinalize)); err != nil {
		t.Fatalf("finalize by the pairing's key: %v", err)
	}
}

// Expiry is judged on every read: past it nothing finds the pairing.
func TestPairingExpiredIsGone(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	ctx := context.Background()
	k := newDaemonKey(t)
	open, approved := start(t, s, k), start(t, s, k)
	if err := s.ApprovePairing(ctx, alice, "a", app.PairRef{Code: string(approved.Code)}, ""); err != nil {
		t.Fatal(err)
	}
	w.clock.Set(w.clock.Now().Add(domain.PairingTTL))
	if _, err := s.PreviewPairing(ctx, alice, app.PairRef{Code: string(open.Code)}); !errors.Is(err, app.ErrPairingNotFound) {
		t.Fatalf("preview: %v", err)
	}
	if err := s.ApprovePairing(ctx, alice, "a", app.PairRef{Token: string(open.Token)}, ""); !errors.Is(err, app.ErrPairingNotFound) {
		t.Fatalf("approve: %v", err)
	}
	if _, err := s.PollPairing(ctx, approved.ID, k.sign(approved.ID, domain.PairActionPoll)); !errors.Is(err, app.ErrPairingNotFound) {
		t.Fatalf("poll: %v", err)
	}
	if _, err := s.FinalizePairing(ctx, approved.ID, k.sign(approved.ID, domain.PairActionFinalize)); !errors.Is(err, app.ErrPairingNotFound) {
		t.Fatalf("finalize: %v", err)
	}
	// The next start deletes the expired rows.
	start(t, s, k)
	w.store.mu.Lock()
	n := len(w.store.st.pairings)
	w.store.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d pairings after the next start, want only the new one", n)
	}
}

// A code an approval used, or one nobody issued, is not found; the token is
// single-use too.
func TestPairingApprovedCodeAndTokenAreSingleUse(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	ctx := context.Background()
	sp := start(t, s, newDaemonKey(t))
	if err := s.ApprovePairing(ctx, alice, "a", app.PairRef{Token: string(sp.Token)}, ""); err != nil {
		t.Fatal(err)
	}
	for name, ref := range map[string]app.PairRef{"code": {Code: string(sp.Code)}, "token": {Token: string(sp.Token)}, "unknown": {Code: "ABCD-EFGH"}} {
		if _, err := s.PreviewPairing(ctx, alice, ref); !errors.Is(err, app.ErrPairingNotFound) {
			t.Fatalf("%s after approval: %v", name, err)
		}
		if err := s.ApprovePairing(ctx, bob, "b", ref, ""); !errors.Is(err, app.ErrPairingNotFound) {
			t.Fatalf("approve by %s again: %v", name, err)
		}
	}
	if st, _ := s.PollPairing(ctx, sp.ID, nil); st.Via != "" {
		t.Fatal("an unsigned poll answered")
	}
}

func TestPairingRefNeedsExactlyOneName(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	for _, ref := range []app.PairRef{{}, {Code: "ABCD-EFGH", Token: strings.Repeat("a", 64)}} {
		if _, err := s.PreviewPairing(context.Background(), alice, ref); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("ref %+v: %v", ref, err)
		}
	}
}

// A malformed code, token or pairing id names no pairing and is never
// looked up; a well-formed unknown one is looked up once.
func TestPairingMalformedNamesAreNotLookedUp(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{})
	ctx := context.Background()
	k := newDaemonKey(t)
	valid := strings.Repeat("ab", 16)
	tests := []struct {
		name  string
		call  func() error
		reads int
	}{
		{"code with NUL", func() error { _, err := s.PreviewPairing(ctx, alice, app.PairRef{Code: "ABCD\x00EFG"}); return err }, 0},
		{"code outside the alphabet", func() error { _, err := s.PreviewPairing(ctx, alice, app.PairRef{Code: "ABCD-EFGU"}); return err }, 0},
		{"code of another length", func() error { _, err := s.PreviewPairing(ctx, alice, app.PairRef{Code: "ABCD-EFG"}); return err }, 0},
		{"token not hex", func() error {
			_, err := s.PreviewPairing(ctx, alice, app.PairRef{Token: strings.Repeat("z", 64)})
			return err
		}, 0},
		{"approve code with NUL", func() error { return s.ApprovePairing(ctx, alice, "a", app.PairRef{Code: "ABCD\x00EFG"}, "") }, 0},
		{"poll id with NUL", func() error { _, err := s.PollPairing(ctx, domain.PairingID(valid[:31]+"\x00"), nil); return err }, 0},
		{"poll id uppercase", func() error { _, err := s.PollPairing(ctx, domain.PairingID(strings.ToUpper(valid)), nil); return err }, 0},
		{"poll id too long", func() error { _, err := s.PollPairing(ctx, domain.PairingID(valid+"ab"), nil); return err }, 0},
		{"finalize empty id", func() error { _, err := s.FinalizePairing(ctx, "", nil); return err }, 0},
		{"well-formed unknown code", func() error { _, err := s.PreviewPairing(ctx, alice, app.PairRef{Code: "ABCD-EFGH"}); return err }, 1},
		{"well-formed unknown id", func() error {
			_, err := s.PollPairing(ctx, domain.PairingID(valid), k.sign(domain.PairingID(valid), domain.PairActionPoll))
			return err
		}, 1},
	}
	for _, tt := range tests {
		w.store.mu.Lock()
		w.store.st.pairingReads = 0
		w.store.mu.Unlock()
		if err := tt.call(); !errors.Is(err, app.ErrPairingNotFound) {
			t.Fatalf("%s: %v, want not found", tt.name, err)
		}
		w.store.mu.Lock()
		n := w.store.st.pairingReads
		w.store.mu.Unlock()
		if n != tt.reads {
			t.Fatalf("%s: %d lookups, want %d", tt.name, n, tt.reads)
		}
	}
}

func TestPairingLimits(t *testing.T) {
	ctx := context.Background()
	t.Run("lookups per user", func(t *testing.T) {
		w := newWorld(t)
		s := w.pairingService(app.PairingConfig{LookupsPerUser: 2})
		ref := app.PairRef{Code: "ABCD-EFGH"}
		for range 2 {
			if _, err := s.PreviewPairing(ctx, alice, ref); !errors.Is(err, app.ErrPairingNotFound) {
				t.Fatal(err)
			}
		}
		if err := s.ApprovePairing(ctx, alice, "a", ref, ""); !errors.Is(err, app.ErrRateLimited) {
			t.Fatalf("third lookup: %v", err)
		}
		if _, err := s.PreviewPairing(ctx, bob, ref); !errors.Is(err, app.ErrPairingNotFound) {
			t.Fatalf("another user's budget: %v", err)
		}
		w.clock.Set(w.clock.Now().Add(time.Minute))
		if _, err := s.PreviewPairing(ctx, alice, ref); !errors.Is(err, app.ErrPairingNotFound) {
			t.Fatalf("after the window: %v", err)
		}
	})
	t.Run("starts per address and in all", func(t *testing.T) {
		w := newWorld(t)
		s := w.pairingService(app.PairingConfig{StartsPerIP: 2, Starts: 3})
		k := newDaemonKey(t)
		for i, from := range []string{"a", "a", "a", "b", "c"} {
			_, err := s.StartPairing(ctx, k.pub, domain.Metadata{}, from)
			want := i == 2 || i == 4 // a's third; the fourth in all
			if errors.Is(err, app.ErrRateLimited) != want {
				t.Fatalf("start %d from %s: %v", i, from, err)
			}
		}
	})
	t.Run("open pairings", func(t *testing.T) {
		w := newWorld(t)
		s := w.pairingService(app.PairingConfig{MaxOpen: 2})
		k := newDaemonKey(t)
		start(t, s, k)
		start(t, s, k)
		if _, err := s.StartPairing(ctx, k.pub, domain.Metadata{}, "x"); !errors.Is(err, app.ErrPairingsFull) {
			t.Fatalf("third open pairing: %v", err)
		}
	})
	t.Run("bad public key", func(t *testing.T) {
		w := newWorld(t)
		s := w.pairingService(app.PairingConfig{})
		if _, err := s.StartPairing(ctx, []byte("short"), domain.Metadata{}, "x"); !errors.Is(err, domain.ErrInvalid) {
			t.Fatal(err)
		}
	})
}

// The machine limit is checked at the approval for early feedback and
// again at finalize, which counts and creates in one commit; a refused
// finalize leaves the pairing open, so it goes through once a machine was
// revoked.
func TestPairingMachineLimit(t *testing.T) {
	w := newWorld(t)
	s := w.pairingService(app.PairingConfig{MaxMachinesPerUser: 1})
	ctx := context.Background()
	pair := func(k daemonKey) (app.StartedPairing, error) {
		sp := start(t, s, k)
		return sp, s.ApprovePairing(ctx, alice, "a", app.PairRef{Code: string(sp.Code)}, "")
	}
	k1, k2, k3 := newDaemonKey(t), newDaemonKey(t), newDaemonKey(t)
	first, err := pair(k1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pair(k2) // both approved while alice has none yet
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.FinalizePairing(ctx, first.ID, k1.sign(first.ID, domain.PairActionFinalize))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinalizePairing(ctx, second.ID, k2.sign(second.ID, domain.PairActionFinalize)); !errors.Is(err, domain.ErrMachineLimit) {
		t.Fatalf("finalize over the limit: %v", err)
	}
	if _, err := pair(k3); !errors.Is(err, domain.ErrMachineLimit) {
		t.Fatalf("approve over the limit: %v", err)
	}
	if err := s.RevokeMachine(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinalizePairing(ctx, second.ID, k2.sign(second.ID, domain.PairActionFinalize)); err != nil {
		t.Fatalf("finalize after a revocation: %v", err)
	}
}
