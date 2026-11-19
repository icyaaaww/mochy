package domain

import (
	"bytes"
	"errors"
	"testing"
)

// Whatever bytes sit in the old channel-key column, opening them never
// panics: a value that is not a sealed key under this key is
// ErrUndecryptable, and a sealed one opens to what was sealed.
func FuzzDecrypt(f *testing.F) {
	key := bytes.Repeat([]byte{7}, 32)
	f.Add([]byte{}, true)
	f.Add([]byte("short"), true)
	f.Add(bytes.Repeat([]byte{1}, 12), true)
	f.Add(bytes.Repeat([]byte{1}, 40), true)
	f.Add(bytes.Repeat([]byte{1}, 40), false)
	f.Fuzz(func(t *testing.T, sealed []byte, goodKey bool) {
		k := key
		if !goodKey {
			k = key[:5]
		}
		plain, err := Decrypt(k, sealed)
		if err != nil {
			if !errors.Is(err, ErrUndecryptable) || plain != "" {
				t.Fatalf("Decrypt = %q, %v; want ErrUndecryptable and no plaintext", plain, err)
			}
			return
		}
		if !goodKey {
			t.Fatal("a key of the wrong length opened a value")
		}
	})
}

// A value sealed by the old server round-trips, and flipping any one bit
// of it makes it undecryptable.
func FuzzDecryptRoundTrip(f *testing.F) {
	f.Add("sk-test", uint16(0))
	f.Add("", uint16(5))
	f.Add("密钥", uint16(300))
	key := bytes.Repeat([]byte{9}, 32)
	f.Fuzz(func(t *testing.T, plain string, bit uint16) {
		sealed := seal(t, key, plain)
		got, err := Decrypt(key, sealed)
		if err != nil || got != plain {
			t.Fatalf("round trip of %q = %q, %v", plain, got, err)
		}
		flipped := bytes.Clone(sealed)
		flipped[int(bit/8)%len(flipped)] ^= 1 << (bit % 8)
		if _, err := Decrypt(key, flipped); !errors.Is(err, ErrUndecryptable) {
			t.Fatalf("a flipped bit still opened: %v", err)
		}
	})
}
