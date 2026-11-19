package domain

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestTakePlaceholderHeader(t *testing.T) {
	slot := AuthSlot{Header: "Authorization", Prefix: "Bearer "}
	tests := []struct {
		name    string
		h       http.Header
		wantErr bool
		want    http.Header
	}{
		{"placeholder removed, others kept",
			http.Header{"Authorization": {"Bearer " + PlaceholderKey}, "X-Other": {PlaceholderKey}},
			false, http.Header{"X-Other": {PlaceholderKey}}},
		{"real key in slot", http.Header{"Authorization": {"Bearer sk-real"}}, true,
			http.Header{"Authorization": {"Bearer sk-real"}}},
		{"missing prefix", http.Header{"Authorization": {PlaceholderKey}}, true,
			http.Header{"Authorization": {PlaceholderKey}}},
		{"slot empty", http.Header{"X-Other": {"v"}}, true, http.Header{"X-Other": {"v"}}},
		{"two values", http.Header{"Authorization": {"Bearer " + PlaceholderKey, "Bearer " + PlaceholderKey}},
			true, http.Header{"Authorization": {"Bearer " + PlaceholderKey, "Bearer " + PlaceholderKey}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := slot.TakePlaceholder(tt.h, "a=1")
			checkPlaceholderErr(t, err, tt.wantErr)
			if q != "a=1" {
				t.Fatalf("query = %q, want untouched", q)
			}
			if !equalHeader(tt.h, tt.want) {
				t.Fatalf("header = %v, want %v", tt.h, tt.want)
			}
		})
	}
}

func TestTakePlaceholderQuery(t *testing.T) {
	slot := AuthSlot{Query: "key"}
	tests := []struct {
		name, raw, want string
		wantErr         bool
	}{
		{"only param", "key=" + PlaceholderKey, "", false},
		{"middle param, order kept", "z=1&key=" + PlaceholderKey + "&a=" + PlaceholderKey, "z=1&a=" + PlaceholderKey, false},
		{"escaped value kept raw", "alt=sse%2Bx&key=" + PlaceholderKey, "alt=sse%2Bx", false},
		{"real key", "key=AIza-real", "key=AIza-real", true},
		{"missing", "alt=sse", "alt=sse", true},
		{"duplicate", "key=" + PlaceholderKey + "&key=" + PlaceholderKey, "key=" + PlaceholderKey + "&key=" + PlaceholderKey, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{"Authorization": {"Bearer " + PlaceholderKey}}
			q, err := slot.TakePlaceholder(h, tt.raw)
			checkPlaceholderErr(t, err, tt.wantErr)
			if q != tt.want {
				t.Fatalf("query = %q, want %q", q, tt.want)
			}
			if len(h.Values("Authorization")) != 1 {
				t.Fatalf("query slot touched a header: %v", h)
			}
		})
	}
}

func TestTakePlaceholderZeroSlot(t *testing.T) {
	h := http.Header{"Authorization": {"Bearer " + PlaceholderKey}}
	q, err := AuthSlot{}.TakePlaceholder(h, "key="+PlaceholderKey)
	if err != nil || q != "key="+PlaceholderKey || len(h) != 1 {
		t.Fatalf("zero slot changed something: q=%q h=%v err=%v", q, h, err)
	}
}

func TestAuthApply(t *testing.T) {
	h := http.Header{"X-Keep": {"1"}}
	Auth{Header: "x-api-key", Prefix: "", Value: kernel.NewSecret("sk-1")}.Apply(h)
	if got := h.Get("X-Api-Key"); got != "sk-1" || h.Get("X-Keep") != "1" {
		t.Fatalf("Apply = %v", h)
	}
	h = http.Header{}
	Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret("sk-2")}.Apply(h)
	if got := h.Get("Authorization"); got != "Bearer sk-2" {
		t.Fatalf("Apply = %q", got)
	}
	h = http.Header{}
	Auth{}.Apply(h)
	if len(h) != 0 {
		t.Fatalf("zero Auth wrote %v", h)
	}
}

func checkPlaceholderErr(t *testing.T, err error, want bool) {
	t.Helper()
	if !want {
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		return
	}
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindBlocked || e.MaybeSent || e.Reason != ReasonInvalidRequest {
		t.Fatalf("err = %v, want Blocked InvalidRequest", err)
	}
	if !errors.Is(err, ErrPlaceholderMissing) || !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err = %v does not wrap the sentinels", err)
	}
}

func equalHeader(a, b http.Header) bool {
	return maps.EqualFunc(a, b, slices.Equal[[]string])
}
