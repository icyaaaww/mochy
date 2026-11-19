package models

import (
	"net/http"
	"strings"
	"testing"
)

// Provider and model writes are read through one bound of 16 MiB
// (decisions.md 3.4): a body of exactly that size is taken, one byte more
// is a 400 and the channel and the model stay as they were. The old
// handlers read the body unbounded.
func TestProviderBodyCap(t *testing.T) {
	const maxBody = 16 << 20
	const body = `{"name":"renamed"}`
	for _, route := range []struct {
		name, path string
		nameOf     func(*api) string
	}{
		{"provider", "/v1/providers/p", func(a *api) string { return a.s.ch.Name() }},
		{"model", "/v1/models/m", func(a *api) string { return a.s.models["m"].Name() }},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, n := range []int{maxBody, maxBody + 1} {
				a := newAPI(t)
				before := route.nameOf(a)
				code, raw := call(t, a.h, http.MethodPut, route.path, strings.Repeat(" ", n-len(body))+body)
				want, name := http.StatusOK, "renamed"
				if n > maxBody {
					want, name = http.StatusBadRequest, before
				}
				if got := route.nameOf(a); code != want || got != name {
					t.Fatalf("%d bytes: %d %.200s, name %q, want %d %q", n, code, raw, got, want, name)
				}
			}
		})
	}
}

// A model description past the old 1 MiB bound is taken: the old handlers
// accepted any size.
func TestModelDescriptionBeyondOneMiBIsTaken(t *testing.T) {
	a := newAPI(t)
	body := map[string]any{"name": "renamed", "description": strings.Repeat("d", 4<<20)}
	a.expect(t, http.MethodPut, "/v1/models/m", body, http.StatusOK)
	if got := a.s.models["m"].Name(); got != "renamed" {
		t.Fatalf("model name = %q", got)
	}
}

// The probe reads at most 64 KiB, and an oversized one reaches no upstream.
func TestProbeBodyCap(t *testing.T) {
	const maxProbeBody = 64 << 10
	const body = `{"provider_id":"ahm"}`
	for _, n := range []int{maxProbeBody, maxProbeBody + 1} {
		probe := &fakeProbe{}
		code, raw := call(t, probeAPI(t, probe), http.MethodPost, "/v1/providers/probe", strings.Repeat(" ", n-len(body))+body)
		want, asked := http.StatusOK, 1
		if n > maxProbeBody {
			want, asked = http.StatusBadRequest, 0
		}
		if code != want || probe.asked != asked {
			t.Fatalf("%d bytes: %d %.200s, probes %d", n, code, raw, probe.asked)
		}
	}
}
