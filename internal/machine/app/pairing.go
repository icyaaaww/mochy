package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/ratelimit"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// Pairing errors the entries map onto statuses.
var (
	// ErrPairingNotFound: no open pairing has that name (unknown, expired,
	// already approved for a lookup, or already confirmed).
	ErrPairingNotFound = errors.New("machine: pairing not found")
	// ErrRateLimited: a pairing limit is used up for this minute.
	ErrRateLimited = errors.New("machine: too many pairing attempts, try again later")
	// ErrPairingSignature: the request is not signed by the pairing's key.
	ErrPairingSignature = errors.New("machine: invalid pairing signature")
)

// PairingConfig bounds pairing. Zero limits are unlimited; MaxOpen
// defaults when zero.
type PairingConfig struct {
	MaxMachinesPerUser int
	// StartsPerIP, Starts and LookupsPerUser are per minute; lookups count
	// both the preview and the approval.
	StartsPerIP    int64
	Starts         int64
	LookupsPerUser int64
	// MaxOpen bounds the pairings unauthenticated starts may keep open.
	MaxOpen int
}

const defaultMaxOpen = 2000

// pairing is the Service's pairing state: its limiters are this process's.
type pairing struct {
	cfg         PairingConfig
	startsPerIP *ratelimit.Limiter
	starts      *ratelimit.Limiter
	lookups     *ratelimit.Limiter
}

func newPairing(cfg PairingConfig, clock kernel.Clock) pairing {
	if cfg.MaxOpen == 0 {
		cfg.MaxOpen = defaultMaxOpen
	}
	return pairing{
		cfg:         cfg,
		startsPerIP: ratelimit.New(clock, cfg.StartsPerIP, time.Minute),
		starts:      ratelimit.New(clock, cfg.Starts, time.Minute),
		lookups:     ratelimit.New(clock, cfg.LookupsPerUser, time.Minute),
	}
}

// StartedPairing is what the daemon gets back; Token goes to its browser only.
type StartedPairing struct {
	ID        domain.PairingID
	Code      domain.PairingCode
	Token     domain.LinkToken
	ExpiresAt time.Time
}

// StartPairing opens a pairing for a daemon's key. from is the requester's
// address, for the per-IP limit.
func (s *Service) StartPairing(ctx context.Context, pub domain.PublicKey, meta domain.Metadata, from string) (StartedPairing, error) {
	if !pub.Valid() {
		return StartedPairing{}, fmt.Errorf("%w: public key must be %d bytes", domain.ErrInvalid, ed25519.PublicKeySize)
	}
	if !s.pair.startsPerIP.Allow(from) || !s.pair.starts.Allow("") {
		return StartedPairing{}, ErrRateLimited
	}
	id, err := domain.NewPairingID(rand.Reader)
	if err != nil {
		return StartedPairing{}, err
	}
	token, err := domain.NewLinkToken(rand.Reader)
	if err != nil {
		return StartedPairing{}, err
	}
	for range 8 { // a code an open pairing holds is drawn again
		code, err := domain.NewPairingCode(rand.Reader)
		if err != nil {
			return StartedPairing{}, err
		}
		now := s.clock.Now()
		p, ev, err := domain.NewPairing(id, pub, meta, code, token, now)
		if err != nil {
			return StartedPairing{}, err
		}
		err = s.do(ctx, func(tx Tx) error { return tx.CreatePairing(p, now, s.pair.cfg.MaxOpen) })
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return StartedPairing{}, err
		}
		return StartedPairing{ID: id, Code: code, Token: token, ExpiresAt: ev.ExpiresAt}, nil
	}
	return StartedPairing{}, ErrPairingsFull
}

// PairStatus is what the daemon's poll sees.
type PairStatus struct {
	Approved bool
	Approver string
	Name     string
	Via      domain.PairVia
}

// PollPairing reports whether the web user approved. sig signs the poll
// with the pairing's key.
func (s *Service) PollPairing(ctx context.Context, id domain.PairingID, sig []byte) (PairStatus, error) {
	p, _, err := s.signedPairing(ctx, s.read, id, domain.PairActionPoll, sig)
	if err != nil {
		return PairStatus{}, err
	}
	if p.State(s.clock.Now()) != domain.PairingApproved {
		return PairStatus{}, nil
	}
	return PairStatus{Approved: true, Approver: p.Approver(), Name: p.Name(), Via: p.Via()}, nil
}

// FinalizePairing is the daemon confirming locally: in one commit the
// pairing is deleted and its machine created, within the owner's limit.
// Before the web user approved it is domain.ErrPairingNotApproved and the
// pairing stays open; of concurrent finalizes one wins, the others find no
// pairing.
func (s *Service) FinalizePairing(ctx context.Context, id domain.PairingID, sig []byte) (kernel.MachineID, error) {
	var mid kernel.MachineID
	err := s.do(ctx, func(tx Tx) error {
		p, ver, err := s.signedPairing(ctx, tx, id, domain.PairActionFinalize, sig)
		if err != nil {
			return err
		}
		ev, err := p.Confirm(s.clock.Now())
		if err != nil {
			return mapPairing(err)
		}
		n, err := tx.LockOwner(ev.Owner)
		if err != nil {
			return err
		}
		if err := s.withinLimit(n); err != nil {
			return err
		}
		if err := tx.DeletePairing(id, ver); errors.Is(err, ErrConflict) {
			return ErrPairingNotFound // a concurrent finalize took it
		} else if err != nil {
			return err
		}
		existing, _, err := tx.GetMachine(ctx, ev.MachineID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := domain.CheckPairable(ev.Fingerprint, existing); err != nil {
			return err
		}
		m := domain.NewPairedMachine(ev)
		if err := tx.CreateMachine(m); err != nil {
			return err
		}
		tx.Emit(MachineTopic(m.ID()))
		mid = m.ID()
		return nil
	})
	return mid, err
}

// withinLimit reports domain.ErrMachineLimit when an owner who has n
// machines may not pair another.
func (s *Service) withinLimit(n int) error {
	if max := s.pair.cfg.MaxMachinesPerUser; max > 0 && n >= max {
		return fmt.Errorf("%w (%d)", domain.ErrMachineLimit, max)
	}
	return nil
}

// signedPairing reads an open pairing and checks that its key signed action.
// A malformed id names no pairing and is never looked up.
func (s *Service) signedPairing(ctx context.Context, r Reader, id domain.PairingID, action string, sig []byte) (*domain.Pairing, int64, error) {
	if _, err := domain.ParsePairingID(string(id)); err != nil {
		return nil, 0, ErrPairingNotFound
	}
	p, ver, err := r.GetPairing(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, ErrPairingNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	if p.State(s.clock.Now()) == domain.PairingExpired {
		return nil, 0, ErrPairingNotFound
	}
	if !ed25519.Verify(ed25519.PublicKey(p.PublicKey()), domain.PairSigningBytes(id, action), sig) {
		return nil, 0, ErrPairingSignature
	}
	return p, ver, nil
}

// PairRef names a pending pairing by exactly one of the code the user typed
// or the token of the link the daemon opened.
type PairRef struct {
	Code  string
	Token string
}

// PairPreview is what the web user sees before approving.
type PairPreview struct {
	Code        domain.PairingCode
	Fingerprint domain.Fingerprint
	Meta        domain.Metadata
	ExpiresAt   time.Time
}

// PreviewPairing shows a pending pairing to p.
func (s *Service) PreviewPairing(ctx context.Context, p kernel.Principal, ref PairRef) (PairPreview, error) {
	if !s.pair.lookups.Allow(string(p.Owner)) {
		return PairPreview{}, ErrRateLimited
	}
	pr, _, _, err := s.pending(ctx, s.read, ref)
	if err != nil {
		return PairPreview{}, err
	}
	return PairPreview{Code: pr.Code(), Fingerprint: pr.Fingerprint(), Meta: pr.Metadata(), ExpiresAt: pr.ExpiresAt()}, nil
}

// ApprovePairing binds a pending pairing to p, under p's machine limit;
// approver is p's login label, which the daemon shows before it confirms.
// Of two approvals one wins, the other finds no pairing.
func (s *Service) ApprovePairing(ctx context.Context, p kernel.Principal, approver string, ref PairRef, name string) error {
	if p.Owner == "" {
		return domain.ErrNotOwner
	}
	if !s.pair.lookups.Allow(string(p.Owner)) {
		return ErrRateLimited
	}
	return s.do(ctx, func(tx Tx) error {
		n, err := tx.LockOwner(p.Owner)
		if err != nil {
			return err
		}
		if err := s.withinLimit(n); err != nil {
			return err
		}
		pr, ver, via, err := s.pending(ctx, tx, ref)
		if err != nil {
			return err
		}
		if err := pr.Approve(p, approver, via, name, s.clock.Now()); err != nil {
			return mapPairing(err)
		}
		if err := tx.SavePairing(pr, ver); errors.Is(err, ErrConflict) {
			return ErrPairingNotFound
		} else if err != nil {
			return err
		}
		return nil
	})
}

// pending finds a pending pairing by ref. A malformed code or token names
// none and is never looked up.
func (s *Service) pending(ctx context.Context, r Reader, ref PairRef) (*domain.Pairing, int64, domain.PairVia, error) {
	var (
		p   *domain.Pairing
		ver int64
		via domain.PairVia
		err error
	)
	switch {
	case ref.Code != "" && ref.Token == "":
		code, perr := domain.ParsePairingCode(ref.Code)
		if perr != nil {
			return nil, 0, "", ErrPairingNotFound
		}
		p, ver, err = r.PairingByCode(ctx, code)
		via = domain.PairViaCode
	case ref.Token != "" && ref.Code == "":
		token, perr := domain.ParseLinkToken(ref.Token)
		if perr != nil {
			return nil, 0, "", ErrPairingNotFound
		}
		p, ver, err = r.PairingByToken(ctx, token.Digest())
		via = domain.PairViaLink
	default:
		return nil, 0, "", fmt.Errorf("%w: give either a code or a token", domain.ErrInvalid)
	}
	if errors.Is(err, ErrNotFound) {
		return nil, 0, "", ErrPairingNotFound
	}
	if err != nil {
		return nil, 0, "", err
	}
	if p.State(s.clock.Now()) != domain.PairingPending {
		return nil, 0, "", ErrPairingNotFound
	}
	return p, ver, via, nil
}

// mapPairing turns a pairing that moved on into not found.
func mapPairing(err error) error {
	if errors.Is(err, domain.ErrPairingExpired) || errors.Is(err, domain.ErrPairingClosed) {
		return fmt.Errorf("%w: %w", ErrPairingNotFound, err)
	}
	return err
}
