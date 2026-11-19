package sealbox

import (
	"bytes"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/machine/domain"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func mustBox(t *testing.T, k []byte) *Box {
	t.Helper()
	b, err := New(k)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func TestNewKeySize(t *testing.T) {
	for _, n := range []int{0, 16, 24, 31, 33} {
		if _, err := New(make([]byte, n)); !errors.Is(err, ErrKeySize) {
			t.Errorf("New(%d bytes) err = %v, want ErrKeySize", n, err)
		}
	}
	if _, err := New(make([]byte, KeySize)); err != nil {
		t.Errorf("New(32 bytes): %v", err)
	}
}

func TestRoundTrip(t *testing.T) {
	b := mustBox(t, key(1))
	cases := []struct {
		name string
		h    http.Header
	}{
		{"multi", http.Header{"Authorization": {"Bearer x"}, "X-A": {"1", "2"}}},
		{"empty", http.Header{}},
		{"nil", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := b.Seal("c1", c.h)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			got, err := b.Open("c1", s)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if !reflect.DeepEqual(got, c.h) {
				t.Fatalf("Open = %v, want %v", got, c.h)
			}
		})
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	b := mustBox(t, key(1))
	h := http.Header{"A": {"b"}}
	s1, _ := b.Seal("c1", h)
	s2, _ := b.Seal("c1", h)
	if bytes.Equal(s1, s2) {
		t.Fatal("two seals of the same input are identical")
	}
}

func TestOpenFailures(t *testing.T) {
	b := mustBox(t, key(1))
	sealed, err := b.Seal("c1", http.Header{"Authorization": {"secret"}})
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	flipped := bytes.Clone(sealed)
	flipped[len(flipped)-1] ^= 0x01
	nonceFlipped := bytes.Clone(sealed)
	nonceFlipped[0] ^= 0x01
	cases := []struct {
		name string
		box  *Box
		id   domain.CallID
		s    domain.SealedHeaders
	}{
		{"other call id", b, "c2", sealed},
		{"flipped ciphertext byte", b, "c1", flipped},
		{"flipped nonce byte", b, "c1", nonceFlipped},
		{"other key", mustBox(t, key(2)), "c1", sealed},
		{"truncated", b, "c1", sealed[:10]},
		{"empty", b, "c1", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, err := c.box.Open(c.id, c.s)
			if !errors.Is(err, ErrOpen) {
				t.Fatalf("Open err = %v, want ErrOpen", err)
			}
			if h != nil {
				t.Fatalf("Open returned headers %v on failure", h)
			}
		})
	}
}
