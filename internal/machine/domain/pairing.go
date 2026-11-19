package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

type PairingState uint8

const (
	PairingPending PairingState = iota + 1
	PairingApproved
	// PairingExpired is never stored: State reports it once ExpiresAt passed.
	PairingExpired
)

// PairingTTL is how long a pairing stays open.
const PairingTTL = 10 * time.Minute

// PairVia is how the web user named the pairing they approved.
type PairVia string

const (
	// PairViaLink: through the verify URL the daemon opened in its browser.
	PairViaLink PairVia = "link"
	// PairViaCode: by typing the short code, which anyone who saw the
	// daemon's screen could have done.
	PairViaCode PairVia = "code"
)

// Pairing is a daemon-initiated request to bind its key to an Owner. The
// Owner is bound at Approve; the machine exists only once the daemon
// confirms locally, having seen which account approved (D-machine-app-16).
// A confirmed pairing is deleted with the machine's creation.
type Pairing struct {
	id        PairingID
	pub       PublicKey
	fp        Fingerprint
	meta      Metadata
	code      PairingCode
	token     TokenDigest
	state     PairingState
	expiresAt time.Time
	owner     kernel.OwnerID
	approver  string
	name      string
	via       PairVia
}

// NewPairing opens a pending pairing. The id, code and token are drawn by
// the caller; only the token's digest is kept.
func NewPairing(id PairingID, pub PublicKey, meta Metadata, code PairingCode, token LinkToken, now time.Time) (*Pairing, PairingRequested, error) {
	if _, err := ParsePairingID(string(id)); err != nil {
		return nil, PairingRequested{}, err
	}
	if !pub.Valid() {
		return nil, PairingRequested{}, fmt.Errorf("%w: public key size %d", ErrInvalid, len(pub))
	}
	if _, err := ParsePairingCode(string(code)); err != nil {
		return nil, PairingRequested{}, err
	}
	if _, err := ParseLinkToken(string(token)); err != nil {
		return nil, PairingRequested{}, err
	}
	p := &Pairing{
		id: id, pub: append(PublicKey(nil), pub...), fp: FingerprintOf(pub),
		meta: meta.Clean(), code: code, token: token.Digest(), state: PairingPending, expiresAt: now.Add(PairingTTL),
	}
	return p, PairingRequested{PairingID: id, Fingerprint: p.fp, ExpiresAt: p.expiresAt}, nil
}

// Approve binds the Owner. approver is the account's login label, shown to
// the daemon's user before it confirms; name defaults to the hostname.
func (p *Pairing) Approve(by kernel.Principal, approver string, via PairVia, name string, now time.Time) error {
	if by.Owner == "" {
		return ErrNotOwner
	}
	switch p.State(now) {
	case PairingExpired:
		return ErrPairingExpired
	case PairingApproved:
		return ErrPairingClosed
	}
	n := CleanLabel(name, MaxNameLen)
	if n == "" {
		n = p.meta.Hostname
	}
	if n == "" {
		n = "computer"
	}
	p.state, p.owner, p.approver, p.name, p.via = PairingApproved, by.Owner, CleanLabel(approver, 255), n, via
	return nil
}

// Confirm is the daemon accepting the approving account locally.
func (p *Pairing) Confirm(now time.Time) (MachinePaired, error) {
	switch p.State(now) {
	case PairingExpired:
		return MachinePaired{}, ErrPairingExpired
	case PairingPending:
		return MachinePaired{}, ErrPairingNotApproved
	}
	return MachinePaired{
		Owner: p.owner, MachineID: machineIDOf(p.pub), PublicKey: p.pub,
		Fingerprint: p.fp, Name: p.name, Meta: p.meta, At: now,
	}, nil
}

func (p *Pairing) ID() PairingID            { return p.id }
func (p *Pairing) PublicKey() PublicKey     { return p.pub }
func (p *Pairing) Code() PairingCode        { return p.code }
func (p *Pairing) Fingerprint() Fingerprint { return p.fp }
func (p *Pairing) Metadata() Metadata       { return p.meta }
func (p *Pairing) ExpiresAt() time.Time     { return p.expiresAt }
func (p *Pairing) Owner() kernel.OwnerID    { return p.owner }
func (p *Pairing) Approver() string         { return p.approver }
func (p *Pairing) Name() string             { return p.name }
func (p *Pairing) Via() PairVia             { return p.via }

// State reports the state as of now, so expiry is judged at read time.
func (p *Pairing) State(now time.Time) PairingState {
	if !now.Before(p.expiresAt) {
		return PairingExpired
	}
	return p.state
}
