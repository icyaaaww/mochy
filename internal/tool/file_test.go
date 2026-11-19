package tool

import (
	"reflect"
	"testing"
)

func TestCollect(t *testing.T) {
	read1 := &FileState{World: "w", Path: "/f", Version: "v1", ReadLimit: 1}
	read2 := &FileState{World: "w", Path: "/f", Version: "v1", ReadOffset: 3, ReadLimit: 1}
	notice := FileNotice{World: "w", Path: "/g", Baseline: "a", Version: "b", Text: "changed"}
	tests := []struct {
		name        string
		in          []FileResult
		wantSources []string
		wantVisible []string
		wantNotices int
	}{
		{"empty", nil, nil, nil, 0},
		// The second read completed first; call order still decides.
		{"parallel reads keep call order", []FileResult{{CallID: "read-1", State: read1}, {CallID: "read-2", State: read2}},
			[]string{"read-1", "read-2"}, []string{"read-1", "read-2"}, 0},
		{"result without state is visible", []FileResult{{CallID: "edit"}}, nil, []string{"edit"}, 0},
		{"notice only", []FileResult{{Notices: []FileNotice{notice}}}, nil, nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fc := Collect(tt.in)
			var sources []string
			for _, s := range fc.States {
				sources = append(sources, s.Source)
			}
			if !reflect.DeepEqual(sources, tt.wantSources) {
				t.Fatalf("sources = %v, want %v", sources, tt.wantSources)
			}
			if len(fc.Visible) != len(tt.wantVisible) {
				t.Fatalf("visible = %v, want %v", fc.Visible, tt.wantVisible)
			}
			for _, id := range tt.wantVisible {
				if !fc.Visible[id] {
					t.Fatalf("%s not visible: %v", id, fc.Visible)
				}
			}
			if len(fc.Notices) != tt.wantNotices {
				t.Fatalf("notices = %v, want %d", fc.Notices, tt.wantNotices)
			}
		})
	}
}

func TestCollectDoesNotAliasInput(t *testing.T) {
	s := &FileState{World: "w", Path: "/f", Version: "v", Source: "stale"}
	fc := Collect([]FileResult{{CallID: "read", State: s}})
	if s.Source != "stale" || fc.States[0].Source != "read" {
		t.Fatalf("input %+v, collected %+v", s, fc.States[0])
	}
}
