package kernel

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestDecodeBase64(t *testing.T) {
	// Payload chosen so standard encoding has '+', '/', and '=' padding.
	raw := []byte{0xfb, 0xff, 0xfe, 0x01, 0x02}
	for _, tc := range []struct {
		name string
		enc  *base64.Encoding
	}{
		{"std", base64.StdEncoding},
		{"raw-std", base64.RawStdEncoding},
		{"url", base64.URLEncoding},
		{"raw-url", base64.RawURLEncoding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeBase64(tc.enc.EncodeToString(raw))
			if err != nil {
				t.Fatalf("DecodeBase64: %v", err)
			}
			if !bytes.Equal(got, raw) {
				t.Fatalf("got %x, want %x", got, raw)
			}
		})
	}
	if _, err := DecodeBase64("not!base64!!!"); err == nil {
		t.Fatal("invalid base64 accepted")
	}
}
