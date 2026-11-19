package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

// crockford is Crockford's base32 alphabet: no I, L, O or U to misread.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// codeLen gives 40 bits of entropy: a pairing lives 10 minutes and lookups
// are limited per user, so the space cannot be searched within its life.
const codeLen = 8

// PairingCode is the one-shot short code in canonical form (8 symbols).
type PairingCode string

// NewPairingCode draws a code from r, which must be a CSPRNG. 256 is a
// multiple of 32, so taking each byte mod 32 is unbiased.
func NewPairingCode(r io.Reader) (PairingCode, error) {
	var b [codeLen]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("machine: draw pairing code: %w", err)
	}
	out := make([]byte, codeLen)
	for i, v := range b {
		out[i] = crockford[v&31]
	}
	return PairingCode(out), nil
}

// ParsePairingCode accepts what a user types: any case, hyphens, spaces and
// tabs, and the usual misreadings (I/L for 1, O for 0). Anything else is not
// a code this package issues.
func ParsePairingCode(s string) (PairingCode, error) {
	var out []byte
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ', '\t':
			continue
		case 'I', 'L':
			r = '1'
		case 'O':
			r = '0'
		}
		if r > 0x7f || strings.IndexByte(crockford, byte(r)) < 0 {
			return "", fmt.Errorf("%w: pairing code symbol %q", ErrInvalid, r)
		}
		out = append(out, byte(r))
	}
	if len(out) != codeLen {
		return "", fmt.Errorf("%w: pairing code length %d", ErrInvalid, len(out))
	}
	return PairingCode(out), nil
}

// Display groups the code as XXXX-XXXX.
func (c PairingCode) Display() string {
	if len(c) != codeLen {
		return string(c)
	}
	return string(c[:4]) + "-" + string(c[4:])
}

// LinkToken is the secret of a pairing's verify URL: 256 bits, hex. The
// daemon hands it to the browser only, and the store keeps only its digest,
// since confirming through it skips the daemon's own prompt.
type LinkToken string

// TokenDigest is SHA-256 of a LinkToken.
type TokenDigest []byte

const tokenBytes = 32

// NewLinkToken draws a token from r, which must be a CSPRNG.
func NewLinkToken(r io.Reader) (LinkToken, error) {
	b := make([]byte, tokenBytes)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("machine: draw link token: %w", err)
	}
	return LinkToken(hex.EncodeToString(b)), nil
}

// Digest is what the store keeps of t.
func (t LinkToken) Digest() TokenDigest {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// pairingIDLen is the hex length of a PairingID (128 bits).
const pairingIDLen = 32

// NewPairingID draws a pairing ID from r, which must be a CSPRNG.
func NewPairingID(r io.Reader) (PairingID, error) {
	b := make([]byte, pairingIDLen/2)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("machine: draw pairing id: %w", err)
	}
	return PairingID(hex.EncodeToString(b)), nil
}

// ParsePairingID accepts only the shape NewPairingID issues: 32 lowercase
// hex digits. Anything else names no pairing and is never looked up.
func ParsePairingID(s string) (PairingID, error) {
	if len(s) != pairingIDLen {
		return "", fmt.Errorf("%w: pairing id length %d", ErrInvalid, len(s))
	}
	for i := range len(s) {
		if c := s[i]; !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return "", fmt.Errorf("%w: pairing id byte %q", ErrInvalid, c)
		}
	}
	return PairingID(s), nil
}

// ParseLinkToken accepts only the shape NewLinkToken issues: 64 lowercase
// hex digits.
func ParseLinkToken(s string) (LinkToken, error) {
	if len(s) != 2*tokenBytes {
		return "", fmt.Errorf("%w: link token length %d", ErrInvalid, len(s))
	}
	for i := range len(s) {
		if c := s[i]; !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return "", fmt.Errorf("%w: link token byte %q", ErrInvalid, c)
		}
	}
	return LinkToken(s), nil
}

// The actions a daemon signs with its pairing key.
const (
	PairActionPoll     = "poll"
	PairActionFinalize = "finalize"
)

// PairSigningBytes is what the daemon signs to poll or finalize: the
// context "mochy-pair-v1", then the pairing ID and the action, each as
// NUL, its decimal length, a colon and the bytes, so no two inputs share an
// encoding. cmd/mochy must produce the same bytes.
func PairSigningBytes(id PairingID, action string) []byte {
	b := []byte("mochy-pair-v1")
	for _, part := range []string{string(id), action} {
		b = append(b, fmt.Sprintf("\x00%d:", len(part))...)
		b = append(b, part...)
	}
	return b
}
