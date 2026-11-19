package direct_test

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	egressdata "github.com/mochyai/mochy/internal/egress/data"
	"github.com/mochyai/mochy/internal/egress/direct"
	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/egress/egresstest"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/testkit/contract"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

var server = egress.Target{Location: egress.LocationServer, Owner: "o1"}

func newSender(t *testing.T, block bool) egress.Sender {
	tr := egressdata.New()
	t.Cleanup(tr.CloseIdleConnections)
	return direct.New(tr, domain.NetPolicy{BlockPrivateNetworks: block})
}

func TestContract(t *testing.T) {
	egresstest.Run(t, egresstest.Provider{
		Caps: egresstest.Caps{PreciseFailure: true, RawRedirect: true, PrivateBlock: true},
		NotApplicable: contract.NotApplicable{
			"ForbiddenHeaders": "the server sends every header the request carries",
			"NotReady":         "a direct sender is always ready; only a machine relay can be offline",
		},
		New: func(t *testing.T) (egress.Sender, egress.Target) {
			return newSender(t, false), server
		},
		Blocking: func(t *testing.T) (egress.Sender, egress.Target) {
			return newSender(t, true), server
		},
	})
}

// chat sends one streaming chat completion to up through the RoundTripper,
// the way an eino-ext client does, carrying the placeholder key.
func chat(t *testing.T, s egress.Sender, up *fakeoai.Server, obs *egress.Observation) (*http.Response, error) {
	t.Helper()
	tpl := egress.RequestTemplate{
		ID:   kernel.RequestID("direct-chat"),
		Auth: egress.Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret("sk-real")},
		Slot: egress.AuthSlot{Header: "Authorization", Prefix: "Bearer "},
	}
	c := &http.Client{Transport: egress.RoundTripper(s, server, tpl, obs),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, up.URL()+"/chat/completions",
		strings.NewReader(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+egress.PlaceholderKey)
	return c.Do(req)
}

func TestStreamsFromFakeOAI(t *testing.T) {
	up := fakeoai.New(t, fakeoai.Text("hel", "lo"))
	var obs egress.Observation
	resp, err := chat(t, newSender(t, false), up, &obs)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("status %d err %v", resp.StatusCode, err)
	}
	for _, want := range []string{`"hel"`, `"lo"`, "[DONE]"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("stream %q lacks %s", b, want)
		}
	}
	reqs := up.Requests()
	if len(reqs) != 1 {
		t.Fatalf("upstream requests = %d, want 1", len(reqs))
	}
	if got := reqs[0].Header.Get("Authorization"); got != "Bearer sk-real" {
		t.Fatalf("upstream Authorization = %q, want the real key", got)
	}
	if !obs.Sent || obs.Status != 200 {
		t.Fatalf("observation = %+v", &obs)
	}
}

func TestBlockingRefusesLoopbackFakeOAI(t *testing.T) {
	up := fakeoai.New(t, fakeoai.Text("never"))
	var obs egress.Observation
	resp, err := chat(t, newSender(t, true), up, &obs)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("Do succeeded with status %d, want refused", resp.StatusCode)
	}
	if !egress.NotSent(err) {
		t.Fatalf("err = %v, want NotSent", err)
	}
	var e *egress.Error
	if !errors.As(err, &e) || e.Kind != egress.KindBlocked || e.Reason != egress.ReasonPrivateNetwork {
		t.Fatalf("err = %v, want Blocked/PrivateNetwork", err)
	}
	if n := len(up.Requests()); n != 0 || up.Pending() != 1 {
		t.Fatalf("upstream requests = %d pending = %d, want nothing reached it", n, up.Pending())
	}
}
