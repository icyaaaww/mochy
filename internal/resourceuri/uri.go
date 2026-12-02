// Package resourceuri is the grammar of the application resource URIs that
// the model and the clients see. Each registered scheme is one addressing
// root with its own permission boundary and lifetime (docs/decisions.md,
// "全站资源 URI"); a reference is <scheme>:/<path>, a single slash and no
// authority. Anything without a scheme is a native path of the active
// environment and is passed through as written; an unregistered scheme is
// an error, never a path.
//
// The web client parses the same grammar (web/src/shared/uri/resourceUri.ts);
// testdata/cases.json holds the examples both sides check.
package resourceuri

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
)

// The registered schemes, lower case. A scheme is matched case-insensitively
// and always written lower case.
const (
	SchemeSpace      = "space"      // the owner's file space (files.Space)
	SchemeAttachment = "attachment" // a conversation node's immutable attachment
)

// Kind is what a reference addresses.
type Kind uint8

const (
	KindPath       Kind = iota // a native path of the active environment
	KindSpace                  // space:/<path>
	KindAttachment             // attachment:/<node_id>/<n>
)

// AttachmentRef is the n-th binary attachment part of a node, from 0.
type AttachmentRef struct {
	Node  kernel.NodeID
	Index int
}

// Parsed is one reference.
type Parsed struct {
	Kind Kind
	// Path is the native path as written for KindPath, and the decoded
	// space path for KindSpace: no leading or trailing '/', "" for the root.
	Path string
	// Dir reports a KindSpace reference that names a directory: the root,
	// or a path written with one trailing '/'.
	Dir        bool
	Attachment AttachmentRef // KindAttachment
}

var (
	// ErrMalformedURI is a registered scheme written against its grammar.
	ErrMalformedURI = errors.New("resourceuri: malformed resource URI")
	// ErrUnknownScheme is a scheme nothing registers.
	ErrUnknownScheme = errors.New("resourceuri: unknown resource URI scheme")
)

// retired maps a scheme an earlier release wrote to the scheme that
// replaced it, so a reference still in an old conversation fails with the
// form to use instead.
var retired = map[string]string{"files": SchemeSpace, "image": SchemeAttachment}

// Parse reads raw in three steps, the same on the web client:
//  1. "<scheme>://..." is always an error: a registered or retired scheme
//     names the single-slash form to use, any other is unknown;
//  2. a one-letter scheme is a Windows drive ("C:/a", "C:foo"), a path;
//  3. any other "<scheme>:" must be registered and follow its grammar.
//
// Everything else is a native path: one that does not open with a letter
// and then letters, digits, '+', '-' or '.' up to its first ':', such as a
// path starting with '/' or '.' or one with '/' before its first ':'.
func Parse(raw string) (Parsed, error) {
	scheme, rest, ok := splitScheme(raw)
	if !ok {
		return Parsed{Kind: KindPath, Path: raw}, nil
	}
	name := strings.ToLower(scheme)
	if after, ok := strings.CutPrefix(rest, "//"); ok {
		return Parsed{}, authorityErr(raw, name, strings.TrimLeft(after, "/"))
	}
	if len(scheme) == 1 {
		return Parsed{Kind: KindPath, Path: raw}, nil
	}
	switch name {
	case SchemeSpace:
		return parseSpace(raw, rest)
	case SchemeAttachment:
		return parseAttachment(raw, rest)
	}
	return Parsed{}, fmt.Errorf("%w %q in %q", ErrUnknownScheme, name, raw)
}

// CutSpace reports whether raw is written in the space scheme, in any
// case, and returns what follows "<scheme>:/" as written, still escaped.
// It does not read the rest, so a caller may take it as more than a path,
// as Glob takes a pattern; Parse is the check of a reference.
func CutSpace(raw string) (rest string, ok bool) {
	scheme, after, ok := splitScheme(raw)
	if !ok || !strings.EqualFold(scheme, SchemeSpace) {
		return "", false
	}
	rest, ok = strings.CutPrefix(after, "/")
	if !ok || strings.HasPrefix(rest, "/") {
		return "", false
	}
	return rest, true
}

// FormatSpace writes the space path rel ("" for the root, one trailing '/'
// for a directory) as a space reference. rel must be a valid space path
// (files/domain.Path); Parse reads the result back to it.
func FormatSpace(rel string) string {
	return SchemeSpace + ":/" + EscapeSpacePath(rel)
}

// EscapeSpacePath escapes a space path, or a path relative to a space
// reference, for writing after "space:/" or after such a reference and '/'.
func EscapeSpacePath(rel string) string { return spaceEscaper.Replace(rel) }

// spaceEscaper escapes the bytes a space reference cannot carry raw.
var spaceEscaper = strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F")

// splitScheme splits "<scheme>:<rest>" where scheme is a letter followed by
// letters, digits, '+', '-' or '.'.
func splitScheme(raw string) (scheme, rest string, ok bool) {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'):
		case i > 0 && c == ':':
			return raw[:i], raw[i+1:], true
		default:
			return "", "", false
		}
	}
	return "", "", false
}

// authorityErr refuses "<name>://<after>".
func authorityErr(raw, name, after string) error {
	if name == SchemeSpace || name == SchemeAttachment {
		return malformed(raw, name, after)
	}
	err := fmt.Errorf("%w %q in %q", ErrUnknownScheme, name, raw)
	switch retired[name] {
	case SchemeSpace: // the old suffix was a raw path
		return withHint(err, FormatSpace(after))
	case SchemeAttachment:
		return withHint(err, SchemeAttachment+":/"+after)
	}
	return err
}

// malformed refuses raw and names the canonical form <name>:/<rest>.
func malformed(raw, name, rest string) error {
	return withHint(fmt.Errorf("%w %q", ErrMalformedURI, raw), name+":/"+rest)
}

// withHint names the form to use instead, when that form is itself valid.
func withHint(err error, hint string) error {
	if _, herr := Parse(hint); herr != nil {
		return err
	}
	return fmt.Errorf("%w; use %s", err, hint)
}

func parseSpace(raw, rest string) (Parsed, error) {
	body, ok := strings.CutPrefix(rest, "/")
	if !ok {
		return Parsed{}, malformed(raw, SchemeSpace, rest)
	}
	if strings.ContainsAny(body, "?#") {
		return Parsed{}, fmt.Errorf("%w %q: a raw '?' or '#'", ErrMalformedURI, raw)
	}
	if body == "" {
		return Parsed{Kind: KindSpace, Dir: true}, nil
	}
	body, dir := strings.CutSuffix(body, "/")
	segs := strings.Split(body, "/")
	for i, s := range segs {
		seg, err := unescape(s)
		if err != nil {
			return Parsed{}, fmt.Errorf("%w %q: %v", ErrMalformedURI, raw, err)
		}
		segs[i] = seg
	}
	return Parsed{Kind: KindSpace, Path: strings.Join(segs, "/"), Dir: dir}, nil
}

// unescape decodes one space segment and checks what it decodes to.
func unescape(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		hi, lo := unhex(s, i+1), unhex(s, i+2)
		if hi < 0 || lo < 0 {
			return "", fmt.Errorf("bad escape in segment %q", s)
		}
		b.WriteByte(byte(hi<<4 | lo))
		i += 2
	}
	seg := b.String()
	switch {
	case seg == "":
		return "", errors.New("empty segment")
	case seg == "." || seg == "..":
		return "", fmt.Errorf("dot segment %q", seg)
	case strings.Contains(seg, "/"):
		return "", fmt.Errorf("segment %q holds '/'", s)
	case !utf8.ValidString(seg):
		return "", fmt.Errorf("segment %q is not utf-8", s)
	case strings.IndexFunc(seg, unicode.IsControl) >= 0:
		return "", fmt.Errorf("segment %q holds a control character", s)
	}
	return seg, nil
}

// unhex is the value of the hex digit at s[i], or -1.
func unhex(s string, i int) int {
	if i >= len(s) {
		return -1
	}
	switch c := s[i]; {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// parseAttachment reads "/<node_id>/<n>": a kernel ID and a decimal index
// without leading zeros that fits a signed 32-bit int.
func parseAttachment(raw, rest string) (Parsed, error) {
	body, ok := strings.CutPrefix(rest, "/")
	if !ok {
		return Parsed{}, malformed(raw, SchemeAttachment, rest)
	}
	node, n, ok := strings.Cut(body, "/")
	if !ok {
		return Parsed{}, fmt.Errorf("%w %q: want attachment:/<node_id>/<n>", ErrMalformedURI, raw)
	}
	id, err := kernel.ParseID[kernel.NodeID](node)
	if err != nil {
		return Parsed{}, fmt.Errorf("%w %q: %v", ErrMalformedURI, raw, err)
	}
	idx, err := strconv.ParseUint(n, 10, 31)
	if err != nil || n != "0" && n[0] == '0' {
		return Parsed{}, fmt.Errorf("%w %q: index %q", ErrMalformedURI, raw, n)
	}
	return Parsed{Kind: KindAttachment, Attachment: AttachmentRef{Node: id, Index: int(idx)}}, nil
}
