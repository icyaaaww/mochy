package domain

import "testing"

func FuzzPairingNames(f *testing.F) {
	for _, s := range []string{"", "0000-0000", "abcd efgh", "!invalid!", "0123456789abcdef0123456789abcdef"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if code, err := ParsePairingCode(s); err == nil {
			if got, err := ParsePairingCode(code.Display()); err != nil || got != code {
				t.Fatalf("code round trip: %q %v", got, err)
			}
		}
		if id, err := ParsePairingID(s); err == nil {
			if got, err := ParsePairingID(string(id)); err != nil || got != id {
				t.Fatalf("id round trip: %q %v", got, err)
			}
		}
	})
}
