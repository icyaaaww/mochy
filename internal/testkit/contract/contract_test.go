package contract

import (
	"fmt"
	"testing"
)

// recorder is a testing.TB that records how a call ended instead of
// ending the test.
type recorder struct {
	testing.TB
	fatal, skip string
}

func (r *recorder) Helper()             {}
func (r *recorder) Logf(string, ...any) {}
func (r *recorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	panic(r)
}
func (r *recorder) Skipf(format string, args ...any) {
	r.skip = fmt.Sprintf(format, args...)
	panic(r)
}

func run(f func(tb testing.TB)) (r *recorder) {
	r = &recorder{}
	defer func() {
		if p := recover(); p != nil && p != r {
			panic(p)
		}
	}()
	f(r)
	return r
}

func TestNotApplicable(t *testing.T) {
	na := NotApplicable{"Break": "no backend", "Empty": ""}
	tests := []struct {
		name        string
		call        func(tb testing.TB)
		fatal, skip bool
		has         bool
	}{
		{"present, undeclared", func(tb testing.TB) { na.Has(tb, "Logs", true) }, false, false, true},
		{"absent, declared", func(tb testing.TB) { na.Has(tb, "Break", false) }, false, false, false},
		{"absent, undeclared fails", func(tb testing.TB) { na.Has(tb, "Logs", false) }, true, false, false},
		{"present, declared is stale", func(tb testing.TB) { na.Has(tb, "Break", true) }, true, false, false},
		{"declared without a reason", func(tb testing.TB) { na.Has(tb, "Empty", false) }, true, false, false},
		{"Need skips with the reason", func(tb testing.TB) { na.Need(tb, "Break", false) }, false, true, false},
		{"Need runs when present", func(tb testing.TB) { na.Need(tb, "Logs", true) }, false, false, false},
		{"Need fails when undeclared", func(tb testing.TB) { na.Need(tb, "Logs", false) }, true, false, false},
		{"Known accepts the suite's names", func(tb testing.TB) { na.Known(tb, "Break", "Empty", "Logs") }, false, false, false},
		{"Known refuses another name", func(tb testing.TB) { na.Known(tb, "Logs") }, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := run(tt.call)
			if (r.fatal != "") != tt.fatal || (r.skip != "") != tt.skip {
				t.Fatalf("fatal %q, skip %q; want fatal %v, skip %v", r.fatal, r.skip, tt.fatal, tt.skip)
			}
			if tt.skip && r.skip != "Break not applicable: no backend" {
				t.Fatalf("skip = %q, want the declared reason", r.skip)
			}
		})
	}
	if !na.Has(t, "Logs", true) || na.Has(t, "Break", false) {
		t.Fatal("Has does not report presence")
	}
}
