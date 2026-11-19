package domain

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func testKey(seed byte) (PublicKey, ed25519.PrivateKey) {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	return PublicKey(priv.Public().(ed25519.PublicKey)), priv
}

const testToken LinkToken = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

func newTestPairing(t *testing.T) *Pairing {
	t.Helper()
	pub, _ := testKey(1)
	code, err := NewPairingCode(bytes.NewReader(bytes.Repeat([]byte{7}, 16)))
	if err != nil {
		t.Fatal(err)
	}
	p, ev, err := NewPairing(PairingID(strings.Repeat("ab", 16)), pub, Metadata{Hostname: "laptop\u202e", OS: "darwin"}, code, testToken, t0)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Fingerprint != FingerprintOf(pub) || !ev.ExpiresAt.Equal(t0.Add(PairingTTL)) {
		t.Fatalf("event %+v", ev)
	}
	return p
}

var alice = kernel.Principal{Owner: "alice", Subject: "alice-sub"}

func TestPairingFlow(t *testing.T) {
	tests := []struct {
		name string
		run  func(p *Pairing) error
		want error
	}{
		{"approve then confirm", func(p *Pairing) error {
			if err := p.Approve(alice, "alice@example.com", PairViaCode, "", t0); err != nil {
				return err
			}
			if p.Approver() != "alice@example.com" || p.Via() != PairViaCode || p.Name() != "laptop" {
				t.Errorf("approved %q %q %q", p.Approver(), p.Via(), p.Name())
			}
			ev, err := p.Confirm(t0.Add(time.Minute))
			if err == nil && (ev.Owner != "alice" || ev.Name != "laptop" || ev.MachineID == "" || !ev.At.Equal(t0.Add(time.Minute))) {
				t.Errorf("paired %+v", ev)
			}
			return err
		}, nil},
		{"confirm before approve stays open", func(p *Pairing) error {
			_, err := p.Confirm(t0)
			if p.State(t0) != PairingPending {
				t.Errorf("state %v after an early confirm", p.State(t0))
			}
			return err
		}, ErrPairingNotApproved},
		{"anonymous approve", func(p *Pairing) error { return p.Approve(kernel.Principal{}, "", PairViaCode, "", t0) }, ErrNotOwner},
		{"approve at expiry", func(p *Pairing) error { return p.Approve(alice, "a", PairViaCode, "", t0.Add(PairingTTL)) }, ErrPairingExpired},
		{"approve a nanosecond before expiry", func(p *Pairing) error {
			return p.Approve(alice, "a", PairViaCode, "", t0.Add(PairingTTL-time.Nanosecond))
		}, nil},
		{"confirm a nanosecond before expiry", func(p *Pairing) error {
			_ = p.Approve(alice, "a", PairViaCode, "", t0)
			_, err := p.Confirm(t0.Add(PairingTTL - time.Nanosecond))
			return err
		}, nil},
		{"approve twice", func(p *Pairing) error {
			_ = p.Approve(alice, "a", PairViaCode, "", t0)
			return p.Approve(alice, "a", PairViaLink, "", t0)
		}, ErrPairingClosed},
		{"confirm after expiry", func(p *Pairing) error {
			_ = p.Approve(alice, "a", PairViaCode, "", t0)
			_, err := p.Confirm(t0.Add(PairingTTL))
			return err
		}, ErrPairingExpired},
		{"name is cleaned", func(p *Pairing) error {
			err := p.Approve(alice, "a", PairViaLink, " Work\u200b ", t0)
			if p.Name() != "Work" {
				t.Errorf("name %q", p.Name())
			}
			return err
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(newTestPairing(t)); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPairingKeepsOnlyTheTokenDigest(t *testing.T) {
	p := newTestPairing(t)
	sum := sha256.Sum256([]byte(testToken))
	if !bytes.Equal(p.Snapshot().Token, sum[:]) || bytes.Contains(p.Snapshot().Token, []byte(testToken)) {
		t.Fatalf("stored %x", p.Snapshot().Token)
	}
}

func TestNewPairingRejects(t *testing.T) {
	pub, _ := testKey(1)
	id := PairingID(strings.Repeat("ab", 16))
	for name, run := range map[string]func() error{
		"short key": func() error { _, _, err := NewPairing(id, pub[:5], Metadata{}, "ABCD1234", testToken, t0); return err },
		"bad id":    func() error { _, _, err := NewPairing("p1", pub, Metadata{}, "ABCD1234", testToken, t0); return err },
		"bad code":  func() error { _, _, err := NewPairing(id, pub, Metadata{}, "ABCD", testToken, t0); return err },
		"bad token": func() error { _, _, err := NewPairing(id, pub, Metadata{}, "ABCD1234", "x", t0); return err },
	} {
		if err := run(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParsePairingCode(t *testing.T) {
	tests := []struct {
		in   string
		want PairingCode
		ok   bool
	}{
		{"abcd-efgh", "ABCDEFGH", true},
		{"oIl2 3\t456", "01123456", true},
		{"ABCD-EFG", "", false},
		{"ABCD-EFGHJ", "", false},
		{"ABCD-EFGU", "", false},
		{"ABCD\x00EFG", "", false},
		{"ÄBCD-EFGH", "", false},
	}
	for _, tt := range tests {
		got, err := ParsePairingCode(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParsePairingCode(%q) = %q, %v", tt.in, got, err)
		}
	}
	if d := PairingCode("ABCDEFGH").Display(); d != "ABCD-EFGH" {
		t.Errorf("display %q", d)
	}
}

func TestPairingCodeIsUnbiasedCrockford(t *testing.T) {
	c, err := NewPairingCode(bytes.NewReader([]byte{0, 31, 32, 255, 1, 2, 3, 4}))
	if err != nil || c != "0Z0Z1234" {
		t.Fatalf("code %q %v", c, err)
	}
}

func TestParsePairingID(t *testing.T) {
	valid := strings.Repeat("ab", 16)
	for _, bad := range []string{"", valid[:31] + "\x00", strings.Repeat("zz", 16), strings.ToUpper(valid), valid + "ab"} {
		if _, err := ParsePairingID(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParsePairingID(%q) = %v", bad, err)
		}
	}
	if id, err := ParsePairingID(valid); err != nil || id != PairingID(valid) {
		t.Errorf("valid id %q %v", id, err)
	}
}

func TestFingerprintIsOpenSSHStyle(t *testing.T) {
	pub, _ := testKey(1)
	sum := sha256.Sum256(pub)
	if got, want := FingerprintOf(pub), Fingerprint("SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:])); got != want {
		t.Fatalf("fingerprint %q, want %q", got, want)
	}
}

func TestCleanLabel(t *testing.T) {
	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"  box  ", 10, "box"},
		{"a\u202eb\u200bc\x00d\x7f\u0085e\ufeff\u2066f", 20, "abcdef"},
		{"日本語のホスト名", 3, "日本語"},
		{"\u200b\u200b", 5, ""},
	}
	for _, tt := range tests {
		if got := CleanLabel(tt.in, tt.max); got != tt.want {
			t.Errorf("CleanLabel(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
		}
	}
}
