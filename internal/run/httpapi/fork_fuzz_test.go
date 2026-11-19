package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/run/domain"
)

func FuzzForkTarget(f *testing.F) {
	for _, seed := range []string{`{"from":"n1"}`, `{"from_no":1}`, `{"from_root":true}`, `{}`, `{"from":"n1","from_root":true}`, `{"from_no":-1}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var in forkJSON
		if json.Unmarshal(raw, &in) != nil {
			return
		}
		got, err := forkTarget("tree", in)
		n := 0
		for _, present := range []bool{in.From != "", in.FromNo != 0, in.FromRoot} {
			if present {
				n++
			}
		}
		if n != 1 || in.FromNo < 0 {
			if err == nil {
				t.Fatalf("accepted ambiguous target %+v", in)
			}
			return
		}
		if err == nil && (got.Kind != domain.TargetFork || got.Tree != "tree" || got.FromNode != in.From || got.AtNo != in.FromNo || got.FromRoot != in.FromRoot) {
			t.Fatalf("target %+v does not preserve %+v", got, in)
		}
	})
}
