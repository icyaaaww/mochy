package report

import (
	"reflect"
	"strings"
	"testing"
)

// full is a report of mode that can be compared: every flow run, on a
// clean checkout of commit, serving frontend ui unchanged.
func full(mode, commit, ui string, status map[string]string, order ...string) Report {
	r := rep(mode, status, order...)
	r.Server = Server{Name: "new", Commit: commit}
	r.Runs = MinRuns
	if mode == OldMode {
		r.Server.Name = "old"
	}
	r.Frontend = served(ui)
	return r
}

// served is the frontend record of a report built from a clean checkout of
// commit and served unchanged.
func served(commit string) map[string]any {
	return map[string]any{"commit": commit, "unchanged": true, "served": true, "built": true, "before": map[string]any{"status": ""}}
}

// with returns served(commit) with key set to v.
func with(commit, key string, v any) map[string]any {
	m := served(commit)
	m[key] = v
	return m
}

func fourModes(head string) []Report {
	pass := map[string]string{"load": Pass, "send": Pass}
	return []Report{
		full(OldMode, OldCommit, FrontendCommit, pass, "load", "send"),
		full("sqlite", head, FrontendCommit, pass, "load", "send"),
		full("multi", head, FrontendCommit, pass, "load", "send"),
	}
}

// Reports that cannot be set side by side are refused, each reason named.
func TestUnmatched(t *testing.T) {
	tests := []struct {
		name  string
		plant func([]Report) []Report
		want  string // a substring of the one reason; "" means comparable
	}{
		{"comparable", func(r []Report) []Report { return r }, ""},
		{"new-server commits differ", func(r []Report) []Report { r[2].Server.Commit = "other"; return r }, "multi ran new-server commit other"},
		{"dirty new-server", func(r []Report) []Report { r[1].Server.Dirty = true; return r }, "sqlite ran on a dirty checkout"},
		{"dirty old", func(r []Report) []Report { r[0].Server.Dirty = true; return r }, "old ran on a dirty checkout"},
		{"partial run", func(r []Report) []Report { r[2].Only = "load"; return r }, "multi ran only load"},
		{"frontend changed", func(r []Report) []Report {
			r[1].Frontend = with(FrontendCommit, "unchanged", false)
			return r
		}, "sqlite did not serve the frontend checkout unchanged"},
		{"dry run", func(r []Report) []Report {
			r[1].Frontend = with(FrontendCommit, "served", false)
			return r
		}, "sqlite did not serve"},
		{"cached build", func(r []Report) []Report {
			r[1].Frontend = with(FrontendCommit, "built", false)
			return r
		}, "sqlite served a frontend build it did not make from the checkout"},
		{"no build record", func(r []Report) []Report {
			r[1].Frontend = map[string]any{"commit": FrontendCommit, "unchanged": true, "served": true}
			return r
		}, "sqlite served a frontend build it did not make from the checkout"},
		{"dirty frontend checkout", func(r []Report) []Report {
			r[1].Frontend = with(FrontendCommit, "before", map[string]any{"status": " M src/a.ts"})
			return r
		}, "sqlite served a frontend checkout with uncommitted changes"},
		{"another frontend commit", func(r []Report) []Report {
			r[2].Frontend = served("6b99cef8")
			return r
		}, "multi served frontend 6b99cef8, want the pinned " + FrontendCommit},
		{"other old commit", func(r []Report) []Report {
			r[0].Server.Commit = "910e1897"
			return r
		}, "old ran 910e1897, want the pinned " + OldCommit},
		{"single run", func(r []Report) []Report { r[2].Runs = 1; return r }, "multi ran 1 time(s)"},
		{"no baseline", func(r []Report) []Report { return r[1:] }, "0 old-mode reports"},
		{"mode twice", func(r []Report) []Report { return append(r, r[1]) }, "two reports of mode sqlite"},
		{"unknown mode", func(r []Report) []Report {
			return append(r, full("pg", r[1].Server.Commit, FrontendCommit, map[string]string{"load": Pass, "send": Pass}, "load", "send"))
		}, "unknown mode pg"},
		{"missing mode", func(r []Report) []Report { return r[:2] }, "missing mode multi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Unmatched(tt.plant(fourModes("e0d2ff4")))
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("refused: %v", got)
				}
				return
			}
			if !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Fatalf("reasons %q, want one containing %q", got, tt.want)
			}
		})
	}
}

// The gate fails on a regression and on a new-server failure old never ran; a
// flow failing on both, or on old only, is shown but does not fail it.
func TestFindings(t *testing.T) {
	order := []string{"ok", "regressed", "both", "chaos", "old-only"}
	old := rep(OldMode, map[string]string{"ok": Pass, "regressed": Pass, "both": Fail, "old-only": Fail}, order...)
	cur := rep("multi", map[string]string{"ok": Pass, "regressed": Flaky, "both": Fail, "chaos": Fail, "old-only": Pass}, order...)
	got := Compare([]Report{old, cur}).Findings()
	want := []string{"regressed: " + Regression, "chaos: " + NoBaseline}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings %q, want %q", got, want)
	}
	pass := Compare([]Report{rep(OldMode, map[string]string{"a": Pass}, "a"), rep("pg", map[string]string{"a": Pass}, "a")})
	if f := pass.Findings(); len(f) != 0 {
		t.Fatalf("all passing: findings %q", f)
	}
}
