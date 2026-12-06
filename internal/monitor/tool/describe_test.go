package tool_test

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	monitortool "github.com/mochyai/mochy/internal/monitor/tool"
)

var update = flag.Bool("update", false, "rewrite the golden descriptions")

// The model reads the monitor tools' descriptions and parameters word for
// word; any change to them shows here, and the Monitor tool's
// CompatVersion moves when its contract does.
func TestDescriptionsMatchGolden(t *testing.T) {
	got := map[string]any{}
	for _, tl := range monitortool.Tools(nil) {
		info, err := tl.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		params, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil {
			t.Fatal(err)
		}
		got[info.Name] = map[string]any{"desc": info.Desc, "params": params, "compat_version": tl.Traits().CompatVersion}
	}
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	const golden = "testdata/descriptions_golden.json"
	if *update {
		if err := os.WriteFile(golden, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(b)+"\n" {
		t.Fatalf("descriptions differ from %s; rerun with -update and review the diff\n%s", golden, b)
	}
}
