package toolrt

import (
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

	"github.com/mochyai/mochy/internal/kernel"
)

type otherOpt struct{ n int }

func TestScopeOf(t *testing.T) {
	lease := &kernel.LeaseRef{Key: "k", Gen: 2}
	a := Scope{Owner: "o1", Exec: "e1", Lease: lease}
	b := Scope{Owner: "o2", Exec: "e2"}
	other := einotool.WrapImplSpecificOptFn(func(o *otherOpt) { o.n = 1 })

	tests := []struct {
		name   string
		opts   []einotool.Option
		want   Scope
		wantOK bool
	}{
		{"no options", nil, Scope{}, false},
		{"only foreign options", []einotool.Option{other}, Scope{}, false},
		{"one scope", []einotool.Option{WithScope(a)}, a, true},
		{"among foreign options", []einotool.Option{other, WithScope(a), other}, a, true},
		{"last scope wins", []einotool.Option{WithScope(a), WithScope(b)}, b, true},
		{"zero scope is still set", []einotool.Option{WithScope(Scope{})}, Scope{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ScopeOf(tt.opts...)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if got.Owner != tt.want.Owner || got.Exec != tt.want.Exec || got.Lease != tt.want.Lease {
				t.Fatalf("ScopeOf = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestScopeOfIgnoredByOtherTools(t *testing.T) {
	o := einotool.GetImplSpecificOptions(&otherOpt{}, WithScope(Scope{Owner: "o"}))
	if o.n != 0 {
		t.Fatalf("foreign option read scope: %+v", o)
	}
}
