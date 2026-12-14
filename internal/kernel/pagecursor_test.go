package kernel_test

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

type sampleKey struct {
	P *bool      `json:"p"`
	A *time.Time `json:"a"`
	T string     `json:"t"`
}

// The form tokens had before every list shared the codec: servers of either
// version must keep reading each other's tokens.
var minted = base64.RawURLEncoding.EncodeToString([]byte(`{"p":true,"a":"2026-10-30T12:00:00.123456789Z","t":"t-pin"}`))

func TestPageCursorKeepsTheMintedForm(t *testing.T) {
	p := true
	a := time.Date(2026, 10, 30, 12, 0, 0, 123456789, time.UTC)
	got, err := kernel.EncodePageCursor(sampleKey{P: &p, A: &a, T: "t-pin"})
	if err != nil || got != minted {
		t.Fatalf("EncodePageCursor = %q, %v; want %q", got, err, minted)
	}
	var back sampleKey
	if err := kernel.DecodeStrictPageCursor(minted, &back); err != nil {
		t.Fatalf("DecodePageCursor(golden): %v", err)
	}
	if back.P == nil || !*back.P || back.A == nil || !back.A.Equal(a) || back.T != "t-pin" {
		t.Fatalf("decoded %+v", back)
	}
}

func TestPageCursorRejectsWhatItDidNotMint(t *testing.T) {
	tokens := map[string]string{
		"empty":          "",
		"not base64":     "!!!not-base64!!!",
		"padded":         base64.URLEncoding.EncodeToString([]byte(`{"p":true}`)),
		"std alphabet":   base64.RawStdEncoding.EncodeToString([]byte(`{"t":"\u00ff\u00fe?>"}`)) + "/+",
		"trailing space": base64.RawURLEncoding.EncodeToString([]byte(`{"p":true}`)) + " ",
	}
	for name, body := range map[string]string{
		"not json":        `not json`,
		"unknown field":   `{"p":true,"x":1}`,
		"trailing value":  `{"p":true}{}`,
		"trailing close":  `{"p":true}]`,
		"trailing brace":  `{"p":true}}`,
		"trailing text":   `{"p":true}garbage`,
		"two values":      `null null`,
		"truncated":       `{"p":true`,
		"wrong type":      `{"p":"yes"}`,
		"not an object":   `[1]`,
		"bad time format": `{"a":"yesterday"}`,
	} {
		tokens[name] = base64.RawURLEncoding.EncodeToString([]byte(body))
	}
	for name, raw := range tokens {
		var k sampleKey
		if err := kernel.DecodeStrictPageCursor(raw, &k); !errors.Is(err, kernel.ErrInvalidPageCursor) {
			t.Errorf("%s: DecodePageCursor(%q) = %v, want ErrInvalidPageCursor", name, raw, err)
		}
	}
}

func TestPageCursorEncodeFailureIsAnError(t *testing.T) {
	a := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) // outside what JSON times can hold
	got, err := kernel.EncodePageCursor(sampleKey{A: &a})
	if err == nil || got != "" {
		t.Fatalf("EncodePageCursor(year 10000) = %q, %v; want an error", got, err)
	}
}
