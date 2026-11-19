package domain

import (
	"testing"
)

func TestDeliveryRoute(t *testing.T) {
	root := newRoot(t)
	fg := newTool(t, "fg", root)
	bg := newTool(t, "bg", root)
	bg.SetDelivery(root, Background, "wbg")
	endedRoot := newRoot(t)
	h, l := opened(t, endedRoot, 1, 1)
	endNow(t, endedRoot, h, l, Outcome{Status: Completed})
	orphan := newTool(t, "orphan", newRoot(t))

	tests := []struct {
		name   string
		e      *Execution
		parent *Execution
		want   Route
	}{
		{"root", root, nil, ToNone},
		{"background", bg, root, ToInbox},
		{"background under ended parent", bg, endedRoot, ToInbox},
		{"foreground under live parent", fg, root, ToParent},
		{"foreground under ended parent", orphan, endedRoot, ToNone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeliveryRoute(tc.e, tc.parent); got != tc.want {
				t.Fatalf("route = %s, want %s", got, tc.want)
			}
		})
	}
	if !CanAccess(root, "o1") || CanAccess(root, "o2") {
		t.Fatal("CanAccess must compare Owner only")
	}
}
