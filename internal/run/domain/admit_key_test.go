package domain

import (
	"strings"
	"testing"
)

func FuzzAdmitKey(f *testing.F) {
	for _, seed := range []string{"", "client-id", "client/id", "中文", strings.Repeat("k", 256), strings.Repeat("k", 257), "wake:b1", "delegate:r1:c1"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		key, err := ParseAdmitKey(s)
		if strings.Contains(s, ":") || len(s) > 256 {
			if err == nil {
				t.Fatalf("accepted reserved or over-long key %q", s)
			}
		} else if err != nil || string(key) != s {
			t.Fatalf("opaque key %q became %q, %v", s, key, err)
		}
	})
}
