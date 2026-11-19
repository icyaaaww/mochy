package localfs

import (
	"strings"

	"github.com/mochyai/mochy/internal/blob"
)

// keyPath maps a key to its object file under obj/. Each segment is escaped
// to [a-z0-9_%-], so names are case-free and never a reserved device name
// once prefixed: "d" marks a directory segment and "f" the leaf, which lets
// "a" and "a/b" coexist. A segment grows to at most 1+3*80 = 241 bytes.
func keyPath(key string) (string, error) {
	if err := blob.ValidKey(key); err != nil {
		return "", err
	}
	segs := strings.Split(key, "/")
	var b strings.Builder
	b.WriteString(objDir)
	for i, seg := range segs {
		b.WriteByte('/')
		if i == len(segs)-1 {
			b.WriteByte('f')
		} else {
			b.WriteByte('d')
		}
		escape(&b, seg)
	}
	return b.String(), nil
}

// dirPath maps the complete directory segments of a List prefix, those
// before its last "/", to the directory where the walk starts. ok is false
// when those segments are not a valid key, so no key can match.
func dirPath(prefix string) (dir string, ok bool) {
	i := strings.LastIndexByte(prefix, '/')
	if i < 0 {
		return objDir, true
	}
	if blob.ValidKey(prefix[:i]) != nil {
		return "", false
	}
	var b strings.Builder
	b.WriteString(objDir)
	for seg := range strings.SplitSeq(prefix[:i], "/") {
		b.WriteString("/d")
		escape(&b, seg)
	}
	return b.String(), true
}

// keyOf inverts keyPath; ok is false for a name keyPath never produces.
func keyOf(path string) (key string, ok bool) {
	rest, ok := strings.CutPrefix(path, objDir+"/")
	if !ok {
		return "", false
	}
	segs := strings.Split(rest, "/")
	out := make([]string, len(segs))
	for i, seg := range segs {
		want := byte('d')
		if i == len(segs)-1 {
			want = 'f'
		}
		if seg == "" || seg[0] != want {
			return "", false
		}
		if out[i], ok = unescape(seg[1:]); !ok {
			return "", false
		}
	}
	key = strings.Join(out, "/")
	return key, blob.ValidKey(key) == nil
}

const hexDigits = "0123456789abcdef"

func plain(c byte) bool {
	return 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '_' || c == '-'
}

func escape(b *strings.Builder, seg string) {
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if plain(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&15])
	}
}

func unescape(s string) (string, bool) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if plain(c) {
			out = append(out, c)
			continue
		}
		if c != '%' || i+2 >= len(s) {
			return "", false
		}
		hi, lo := strings.IndexByte(hexDigits, s[i+1]), strings.IndexByte(hexDigits, s[i+2])
		d := byte(hi<<4 | lo)
		if hi < 0 || lo < 0 || plain(d) {
			return "", false // not a name escape writes
		}
		out = append(out, d)
		i += 2
	}
	return string(out), true
}
