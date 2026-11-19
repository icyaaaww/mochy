package blobtest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

// validKeys must all coexist as distinct objects on every provider, whatever
// the file system's case sensitivity, reserved names or NAME_MAX.
var validKeys = []string{
	"a", "a/b", "A", "con", "CON", "nul.txt", "aux/com1/lpt1",
	"a:b", "a.", "a ", "a..", ".hidden", "%41", "%2F", "a%2Fb", "d", "f", "da", "fa",
	"*?<>|\"\\", "文件/名字", "tab\tkey", "x/" + strings.Repeat("s", blob.MaxSegmentLen),
	strings.Repeat(strings.Repeat("k", 72)+"/", 6) + strings.Repeat("k", 74),
}

var invalidKeys = []string{
	"", "/a", "a/", "a//b", ".", "..", "a/./b", "a/../b", "a\xff",
	strings.Repeat("s", blob.MaxSegmentLen+1),
	strings.Repeat(strings.Repeat("k", 72)+"/", 6) + strings.Repeat("k", 75),
}

func testKeyRules(t *testing.T, s Subject) {
	t.Run("valid keys coexist", func(t *testing.T) {
		for i, k := range validKeys {
			if err := blob.ValidKey(k); err != nil {
				t.Fatalf("suite fixture %q rejected by ValidKey: %v", k, err)
			}
			mustPut(t, s.Store, k, []byte(k+"|"+string(rune('0'+i))), "text/plain")
		}
		for i, k := range validKeys {
			wantContent(t, s.Store, k, []byte(k+"|"+string(rune('0'+i))), "text/plain")
		}
		got := list(t, s.Store, "")
		for _, k := range validKeys {
			if _, ok := got[k]; ok {
				continue
			}
			if s.UnlistedUnderObject != "" && underObject(k, validKeys) {
				t.Logf("List misses %q: %s", k, s.UnlistedUnderObject)
				continue
			}
			t.Fatalf("List misses key %q", k)
		}
		for k := range got {
			if !slices.Contains(validKeys, k) {
				t.Fatalf("List returned %q, which was never written", k)
			}
		}
	})
	t.Run("invalid keys rejected before I/O", func(t *testing.T) {
		for _, k := range invalidKeys {
			if !errors.Is(blob.ValidKey(k), blob.ErrInvalidKey) {
				t.Fatalf("suite fixture %q accepted by ValidKey", k)
			}
			wantInvalidKey(t, s.Store, k)
		}
	})
}

// underObject reports whether key continues another of keys past a "/".
func underObject(key string, keys []string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return strings.HasPrefix(key, k+"/") })
}

// untouchedReader fails the test if a Put reads its body.
type untouchedReader struct{ t *testing.T }

func (r untouchedReader) Read([]byte) (int, error) {
	r.t.Error("Put read the body of an invalid key")
	return 0, io.EOF
}

func wantInvalidKey(t *testing.T, st blob.Store, key string) {
	t.Helper()
	ctx := context.Background()
	_, err := st.Put(ctx, key, untouchedReader{t}, declare([]byte("x"), "text/plain"))
	wantErr(t, "Put("+key+")", err, blob.ErrInvalidKey)
	rc, _, err := st.Get(ctx, key, blob.Whole)
	if err == nil {
		rc.Close()
	}
	wantErr(t, "Get("+key+")", err, blob.ErrInvalidKey)
	_, err = st.Stat(ctx, key)
	wantErr(t, "Stat("+key+")", err, blob.ErrInvalidKey)
	wantErr(t, "Delete("+key+")", st.Delete(ctx, key), blob.ErrInvalidKey)
	_, err = st.SignedURL(ctx, key, blob.SignOpts{Method: http.MethodGet, TTL: time.Minute})
	wantErr(t, "SignedURL("+key+")", err, blob.ErrInvalidKey)
	_, err = st.Put(ctx, key, bytes.NewReader(nil), declare(nil, "text/plain"))
	wantErr(t, "Put empty("+key+")", err, blob.ErrInvalidKey)
}
