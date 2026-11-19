package domain

import (
	"encoding/hex"
	"testing"
)

// The bytes a daemon signs are the contract with every installed client:
// cmd/mochy builds them with these same functions, so a test that signs
// with one and verifies with the other passes whatever the layout, and a
// changed layout fails every client already installed. These vectors are
// the layout written out by hand; changing one means a new context string.
func TestSigningBytesAreFixed(t *testing.T) {
	for _, tt := range []struct {
		name string
		got  []byte
		want string // hex
	}{
		{
			// "mochy-machine-hello-v1", then nonce and machine ID, each with
			// a 4-byte big-endian length, then major and minor as 2 bytes.
			"hello",
			HelloSigningBytes([]byte{0, 1, 2, 3, 250}, "m-0123456789abcdef", ProtocolVersion{Major: 1, Minor: 2}),
			"6d6f6368792d6d616368696e652d68656c6c6f2d7631" + "00000005" + "00010203fa" +
				"00000012" + "6d2d30313233343536373839616263646566" + "0001" + "0002",
		},
		{
			// "mochy-pair-v1", then the pairing ID and the action, each as
			// NUL, decimal length, colon, bytes.
			"pair poll",
			PairSigningBytes("pair_abc", PairActionPoll),
			"6d6f6368792d706169722d7631" + "00" + "383a" + "706169725f616263" + "00" + "343a" + "706f6c6c",
		},
		{
			"pair finalize",
			PairSigningBytes("pair_abc", PairActionFinalize),
			"6d6f6368792d706169722d7631" + "00" + "383a" + "706169725f616263" + "00" + "383a" + "66696e616c697a65",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := hex.EncodeToString(tt.got); got != tt.want {
				t.Fatalf("signed bytes changed:\n got %s\nwant %s", got, tt.want)
			}
		})
	}
}
