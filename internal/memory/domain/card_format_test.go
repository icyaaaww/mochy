package domain

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// cardFormatExample is the example card a guide shows.
func cardFormatExample(t *testing.T, guide string) string {
	t.Helper()
	_, rest, ok := strings.Cut(guide, "Example:\n")
	ex, _, ok2 := strings.Cut(rest, "\nRequired:")
	if !ok || !ok2 {
		t.Fatalf("no example card in:\n%s", guide)
	}
	return strings.TrimRight(ex, "\n") + "\n"
}

// Both guides show a card the parser and validator accept, with its
// timestamp in RFC3339 and a link relative to the memory root; only the
// librarian's shows sources.
func TestCardFormatExampleIsAValidCard(t *testing.T) {
	for _, full := range []bool{false, true} {
		raw := cardFormatExample(t, CardFormatGuide(full))
		c, err := ParseCard([]byte(raw))
		if err != nil {
			t.Fatalf("full=%v: example does not parse: %v\n%s", full, err, raw)
		}
		if err := ValidateCard(c, len(raw)); err != nil {
			t.Fatalf("full=%v: example does not validate: %v", full, err)
		}
		if c.UpdatedAt.IsZero() || !strings.Contains(raw, strconv.Quote(c.UpdatedAt.Format(time.RFC3339))) {
			t.Fatalf("full=%v: example has no RFC3339 updated_at:\n%s", full, raw)
		}
		if len(c.Links) == 0 || !strings.HasPrefix(c.Links[0], GlobalCardsPrefix) {
			t.Fatalf("full=%v: example links = %v, want a path under %s", full, c.Links, GlobalCardsPrefix)
		}
		if hasSources := len(c.Sources) > 0; hasSources != full {
			t.Fatalf("full=%v: example has sources = %v", full, hasSources)
		}
		if full && (c.Sources[0].BranchID == "" || c.Body == "" || c.Dimensions.Kind == "") {
			t.Fatalf("librarian example is not a complete card: %+v", c)
		}
	}
}

// The guides name what the validator enforces: every kind in order, both
// origins, the required fields, the size ceiling, and the user's switches.
func TestCardFormatGuideNamesTheRules(t *testing.T) {
	kinds := strings.Join(slices.Sorted(maps.Keys(validCardKinds)), "|")
	for _, full := range []bool{false, true} {
		g := CardFormatGuide(full)
		for _, want := range []string{kinds, OriginBackground, OriginExplicit, "id (unique), title, summary",
			strconv.Itoa(MaxCardBytes), "pinned and frontpage_hidden are the user's switches", "RFC3339"} {
			if !strings.Contains(g, want) {
				t.Errorf("full=%v: guide lacks %q:\n%s", full, want, g)
			}
		}
	}
	if !strings.Contains(CardFormatGuide(false), "sources: a list of {tree_id, branch_id, from_seq, to_seq, at}") {
		t.Error("compact guide does not state the shape of sources")
	}
}

// The compact guide leaves most of the foreground's writable memory tier
// (25 lines, 400 tokens) to the rest of it.
func TestCardFormatCompactFitsTheForegroundTier(t *testing.T) {
	g := CardFormatGuide(false)
	if n := countLines(g); n > 12 {
		t.Fatalf("compact guide is %d lines, want <= 12:\n%s", n, g)
	}
	if n := EstimateTokens(g); n > 220 {
		t.Fatalf("compact guide is %d tokens, want <= 220", n)
	}
}

// A run that can write files and reach the memory root is told the root,
// the layout, the card format and when to write, within 25 lines and 400
// tokens for a root path of ordinary length; any other run, one that can
// write files but reaches no root included, gets one sentence and opens
// nothing. The texts are pinned whole.
func TestForegroundGuideTiers(t *testing.T) {
	for name, root := range map[string]string{"host": "/home/u/.agents/memories", "cloud": ""} {
		g, opens := ForegroundAccessGuide(root, true, true)
		want, err := os.ReadFile(filepath.Join("testdata", "guide-"+name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		if !opens || g+"\n" != string(want) {
			t.Fatalf("%s: writable guide (opens %v) =\n%s\nwant\n%s", name, opens, g, want)
		}
	}
	for _, root := range []string{"", "/home/u/.agents/memories", "/Users/" + strings.Repeat("长", 12) + "/.agents/memories",
		"/srv/" + strings.Repeat("deployment/", 10) + "memories"} {
		g, _ := ForegroundAccessGuide(root, true, true)
		if n, toks := countLines(g), EstimateTokens(g); n > 25 || toks > 400 {
			t.Fatalf("root %q: writable guide is %d lines, %d tokens, want <= 25 and <= 400", root, n, toks)
		}
	}
	for name, in := range map[string]struct {
		root         string
		cloud, write bool
	}{"no file tools": {"/home/u/.agents/memories", true, false}, "no root": {"", false, true}} {
		g, opens := ForegroundAccessGuide(in.root, in.cloud, in.write)
		if opens || g != "Long-term memory is on, but this run cannot open memory files with its file tools." {
			t.Fatalf("%s: guide = %q, opens %v", name, g, opens)
		}
	}
}

// The librarian's manual carries the full card format instead of a field
// list of its own, and both the manual and the foreground guide name the
// global directory as it is.
func TestManualAndGuideNameTheGlobalDirectory(t *testing.T) {
	for _, root := range []string{"", "/home/u/.agents/memories"} {
		manual := LibrarianSystemPrompt(root)
		if !strings.Contains(manual, CardFormatGuide(true)) {
			t.Fatalf("manual does not carry the card format:\n%s", manual)
		}
		guide, _ := ForegroundAccessGuide(root, true, true)
		for _, text := range []string{manual, guide} {
			if !strings.Contains(text, GlobalSummaryRelPath) || !strings.Contains(text, GlobalCardsPrefix) {
				t.Fatalf("text does not name %s and %s:\n%s", GlobalSummaryRelPath, GlobalCardsPrefix, text)
			}
			if strings.Contains(text, LegacyGlobalDir) {
				t.Fatalf("text names the old directory %s:\n%s", LegacyGlobalDir, text)
			}
		}
	}
	if GlobalDir != "global" || GlobalSummaryRelPath != "global/summary.md" || GlobalCardsPrefix != "global/cards/" {
		t.Fatalf("global layout = %s, %s, %s", GlobalDir, GlobalSummaryRelPath, GlobalCardsPrefix)
	}
}

// Paths under global/ are the global section's; the old directory is no
// section and holds no cards, and the global identity keeps its old value.
func TestGlobalPathsAndSectionIdentity(t *testing.T) {
	if !IsCardRelPath("global/cards/a.md") || IsCardRelPath("_global/cards/a.md") || IsCardRelPath("global/cards/x/a.md") {
		t.Fatal("IsCardRelPath does not follow the global directory")
	}
	cases := map[string]string{
		"global/summary.md":          GlobalSectionID,
		"global/cards/a.md":          GlobalSectionID,
		"_global/cards/a.md":         "",
		"sections/work/cards/a.md":   "work",
		"sections/global/cards/a.md": "global",
		"globalish/cards/a.md":       "",
		"sections/work/summary.md":   "work",
	}
	for p, want := range cases {
		if got := SectionOfRelPath(p); got != want {
			t.Errorf("SectionOfRelPath(%q) = %q, want %q", p, got, want)
		}
	}
	if GlobalSectionID != "_global" {
		t.Fatalf("GlobalSectionID = %q: stored vector sections carry the old value", GlobalSectionID)
	}
	for _, sec := range []string{"", GlobalSectionID} {
		if got := SummaryRelPathOfSection(sec); got != "global/summary.md" {
			t.Errorf("SummaryRelPathOfSection(%q) = %q", sec, got)
		}
	}
	if got := SummaryRelPathOfSection("global"); got != "sections/global/summary.md" {
		t.Errorf("SummaryRelPathOfSection(global) = %q: the directory name is not the global identity", got)
	}
}
