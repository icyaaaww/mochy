package resourceuri

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// fixture is testdata/cases.json, which the web client's parser checks too.
type fixture struct {
	Parse []struct {
		In   string `json:"in"`
		Kind string `json:"kind"`
		Path string `json:"path"`
		Dir  bool   `json:"dir"`
		Node string `json:"node"`
		Idx  int    `json:"idx"`
		Err  string `json:"err"`
		Hint string `json:"hint"`
	} `json:"parse"`
	FormatSpace []struct {
		In  string `json:"in"`
		Out string `json:"out"`
	} `json:"format_space"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	b, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Parse) == 0 || len(f.FormatSpace) == 0 {
		t.Fatal("empty fixture")
	}
	return f
}

var kindNames = map[Kind]string{KindPath: "path", KindSpace: "space", KindAttachment: "attachment"}

func TestParseSharedCases(t *testing.T) {
	for _, c := range loadFixture(t).Parse {
		got, err := Parse(c.In)
		if c.Err != "" {
			want := map[string]error{"malformed": ErrMalformedURI, "unknown": ErrUnknownScheme}[c.Err]
			if want == nil || !errors.Is(err, want) {
				t.Errorf("Parse(%q) = %+v, %v; want %s", c.In, got, err, c.Err)
				continue
			}
			hint, hinted := hintOf(err)
			if hinted != (c.Hint != "") || hint != c.Hint {
				t.Errorf("Parse(%q) error %q; want hint %q", c.In, err, c.Hint)
			}
			continue
		}
		want := Parsed{Path: c.Path, Dir: c.Dir}
		for k, n := range kindNames {
			if n == c.Kind {
				want.Kind = k
			}
		}
		if c.Kind == "attachment" {
			want.Path = ""
			want.Attachment = AttachmentRef{Node: kernel.NodeID(c.Node), Index: c.Idx}
		}
		if err != nil || got != want || kindNames[got.Kind] != c.Kind {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", c.In, got, err, want)
		}
	}
}

// hintOf is the canonical form an error names after "; use ".
func hintOf(err error) (string, bool) {
	_, hint, ok := strings.Cut(err.Error(), "; use ")
	return hint, ok
}

func TestFormatSpaceSharedCases(t *testing.T) {
	for _, c := range loadFixture(t).FormatSpace {
		out := FormatSpace(c.In)
		if out != c.Out {
			t.Errorf("FormatSpace(%q) = %q, want %q", c.In, out, c.Out)
		}
		rel, dir := strings.CutSuffix(c.In, "/")
		got, err := Parse(out)
		if err != nil || got != (Parsed{Kind: KindSpace, Path: rel, Dir: dir || rel == ""}) {
			t.Errorf("Parse(FormatSpace(%q)) = %+v, %v; want the path back", c.In, got, err)
		}
	}
}

// Every case the fixture parses as a space path formats back to a
// reference that parses the same.
func TestSpaceRoundTrip(t *testing.T) {
	for _, c := range loadFixture(t).Parse {
		if c.Kind != "space" {
			continue
		}
		p, err := Parse(c.In)
		if err != nil {
			t.Fatal(err)
		}
		rel := p.Path
		if p.Dir && rel != "" {
			rel += "/"
		}
		if back, err := Parse(FormatSpace(rel)); err != nil || back != p {
			t.Errorf("round trip of %q = %+v, %v; want %+v", c.In, back, err, p)
		}
	}
}

// CutSpace takes any reference written in the space scheme and returns its
// rest as written; anything else, a double slash included, is not one.
func TestCutSpace(t *testing.T) {
	for _, tc := range []struct {
		raw, rest string
		ok        bool
	}{
		{"space:/", "", true},
		{"space:/a/**/*.md", "a/**/*.md", true},
		{"SPACE:/a%23b?", "a%23b?", true},
		{"space://a", "", false},
		{"space:a", "", false},
		{"files://a", "", false},
		{"attachment:/n1/0", "", false},
		{"/space:/a", "", false},
		{"a/space:/b", "", false},
		{"", "", false},
	} {
		rest, ok := CutSpace(tc.raw)
		if rest != tc.rest || ok != tc.ok {
			t.Errorf("CutSpace(%q) = (%q, %v), want (%q, %v)", tc.raw, rest, ok, tc.rest, tc.ok)
		}
	}
}

func TestHasAttachmentPrefix(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"attachment:/n1/0", true},
		{"ATTACHMENT:/n1/0", true},
		{"attachment://n1/0", true},
		{"image://n1/0", true},
		{"IMAGE://n1/0", true},
		{"report:2026.pdf", false},
		{"space:/a/b.png", false},
		{"C:/images/a.png", false},
		{"foo/attachment:/n1/0", false},
		{"", false},
	} {
		if got := HasAttachmentPrefix(tc.raw); got != tc.want {
			t.Errorf("HasAttachmentPrefix(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
