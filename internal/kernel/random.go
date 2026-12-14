package kernel

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// RandomHex is n random bytes as 2n lowercase hex digits: the one source of
// the random names the server mints (ids, temp files, holders). Key
// material, secret tokens and nonces are not names and are read from
// crypto/rand where they are used.
func RandomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // crypto/rand.Read never returns an error; it crashes the program instead
	return hex.EncodeToString(b)
}

// NewID is a fresh random id: prefix, then 16 random bytes in hex.
func NewID[T IDType](prefix string) T { return T(prefix + RandomHex(16)) }

// NewUUID is a random (version 4) UUID in its canonical lower-case form.
func NewUUID() string {
	var b [16]byte
	rand.Read(b[:]) // crypto/rand.Read never returns an error; it crashes the program instead
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
