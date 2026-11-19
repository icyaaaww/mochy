package chat

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
)

// Old TestSwitchChannelHandler: the switch-now of a branch's run, live or
// ended, goes to the run's model's router; a provider that model has no
// channel on is a bad request; a branch without a run of the caller's is
// 404. The old 403 for another user's run is the native 404, as cancel's.
func TestSwitchChannelHandler(t *testing.T) {
	ended := execdomain.Outcome{Status: execdomain.Completed}
	for _, tc := range []struct {
		err   error
		ended bool
		want  int
	}{{nil, false, http.StatusOK}, {nil, true, http.StatusOK}, {modeldomain.ErrUnknownChannel, false, http.StatusBadRequest},
		{errors.New("db down"), false, http.StatusInternalServerError}} {
		w := newWorld(t)
		if tc.ended {
			w.addRun("x1", "b1", "run-1", &ended, t0)
		} else {
			w.addRun("x1", "b1", "run-1", nil, t0)
		}
		w.switchErr = tc.err
		rec := w.do(http.MethodPost, "/v1/sessions/b1/switch-channel", nil)
		if rec.Code != tc.want || !slices.Equal(w.switches, []string{"b1 >"}) {
			t.Fatalf("err %v: code=%d switches=%v", tc.err, rec.Code, w.switches)
		}
		if errors.Is(tc.err, modeldomain.ErrUnknownChannel) && !strings.Contains(rec.Body.String(), `"code":"unknown_channel"`) {
			t.Fatalf("body %s", rec.Body.String())
		}
	}
	w := newWorld(t)
	for _, path := range []string{"/v1/sessions/b-none/switch-channel", "/v1/sessions/a:b/switch-channel"} {
		if rec := w.do(http.MethodPost, path, nil); rec.Code != http.StatusNotFound || len(w.switches) != 0 {
			t.Fatalf("%s: %d, switches %v", path, rec.Code, w.switches)
		}
	}
}

// Old TestSwitchChannelHandlerTakesAProvider: a body names the provider to
// switch to; an empty one is the next channel, a malformed or unknown one
// is refused before any switch, and a body over 4 KiB is refused.
func TestSwitchChannelHandlerTakesAProvider(t *testing.T) {
	for _, tc := range []struct {
		body, to string
		want     int
	}{{`{"provider_id":"p2"}`, "p2", http.StatusOK}, {`{}`, "", http.StatusOK}, {``, "", http.StatusOK},
		{`{"provider_id":`, "-", http.StatusBadRequest}, {`{"other":1}`, "-", http.StatusBadRequest},
		{`{"provider_id":"` + strings.Repeat("x", 5000) + `"}`, "-", http.StatusBadRequest}} {
		w := newWorld(t)
		w.addRun("x1", "b1", "run-1", nil, t0)
		rec := w.do(http.MethodPost, "/v1/sessions/b1/switch-channel", tc.body)
		to := "-"
		if len(w.switches) == 1 {
			to = strings.SplitN(w.switches[0], ">", 2)[1]
		}
		if rec.Code != tc.want || to != tc.to {
			t.Fatalf("body %.40q: code=%d to=%q", tc.body, rec.Code, to)
		}
	}
}

// Old TestSwitchChannelHandlerTakesTheProviderSwitchedFrom: the provider
// the user saw the run on reaches the run with the request.
func TestSwitchChannelHandlerTakesTheProviderSwitchedFrom(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"provider_id":"p2","from_provider_id":"p1"}`, "b1 p1>p2"},
		{`{"from_provider_id":" p1 "}`, "b1 p1>"},
		{`{"provider_id":"p2"}`, "b1 >p2"},
	} {
		w := newWorld(t)
		w.addRun("x1", "b1", "run-1", nil, t0)
		rec := w.do(http.MethodPost, "/v1/sessions/b1/switch-channel", tc.body)
		if rec.Code != http.StatusOK || !slices.Equal(w.switches, []string{tc.want}) || rec.Body.String() != `{"status":"switching"}`+"\n" {
			t.Fatalf("body %q: code=%d switches=%v resp=%q", tc.body, rec.Code, w.switches, rec.Body.String())
		}
	}
}
