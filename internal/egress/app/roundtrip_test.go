package app

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

const plain = "sk-live-0123456789"

// stack is what host and model assemble: the composed Sender wrapped as
// one model client transport binding.
func stack(tr *fakeTransport, t egress.Target, slot egress.AuthSlot, obs *egress.Observation) http.RoundTripper {
	s := ByLocation(map[egress.Location]egress.Sender{
		egress.LocationServer: NewDirectSender(tr, domain.NetPolicy{}),
	})
	tpl := egress.RequestTemplate{
		ID:      "req-rt",
		Attempt: egress.Attempt{ChannelID: "ch1", Format: "openai"},
		Auth:    egress.Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret(plain)},
		Slot:    slot,
	}
	return egress.RoundTripper(s, t, tpl, obs)
}

var headerSlot = egress.AuthSlot{Header: "Authorization", Prefix: "Bearer "}

// sdkRequest is what a model client sends with PlaceholderKey configured.
func sdkRequest(t *testing.T, slot egress.AuthSlot) *http.Request {
	t.Helper()
	url := "https://api.example.com/v1/chat/completions"
	if slot.Query != "" {
		url += "?alt=sse&" + slot.Query + "=" + egress.PlaceholderKey
	}
	hr, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	hr.Header.Set("Content-Type", "application/json")
	if slot.Query == "" {
		hr.Header.Set(slot.Header, slot.Prefix+egress.PlaceholderKey)
	}
	return hr
}

func TestPlaintextOnlyInOutgoingHeader(t *testing.T) {
	for _, slot := range []egress.AuthSlot{headerSlot, {Header: "Authorization", Prefix: "Bearer ", Query: "key"}} {
		t.Run(fmt.Sprintf("query=%q", slot.Query), func(t *testing.T) {
			tr := &fakeTransport{resp: okResp("ok")}
			var obs egress.Observation
			hr := sdkRequest(t, slot)
			resp, err := stack(tr, server, slot, &obs).RoundTrip(hr)
			if err != nil {
				t.Fatalf("RoundTrip: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			if tr.calls != 1 || !obs.Sent || obs.Status != http.StatusOK || obs.Err() != nil {
				t.Fatalf("calls=%d observation=%+v", tr.calls, &obs)
			}

			if got := tr.wire.Values("Authorization"); len(got) != 1 || got[0] != "Bearer "+plain {
				t.Fatalf("outgoing Authorization = %q, want the real credential once", got)
			}
			r := tr.gotReq
			seen := map[string]string{
				"request header":  fmt.Sprint(r.Header),
				"request url":     r.URL,
				"request body":    string(r.Body),
				"request attempt": fmt.Sprintf("%+v", r.Attempt),
				"auth (printed)":  fmt.Sprintf("%+v %v", r.Auth, r.Auth),
				"sdk request":     fmt.Sprint(hr.URL, hr.Header),
				"response":        fmt.Sprint(resp.Header, string(body)),
				"observation":     fmt.Sprintf("%+v %v", &obs, obs.Err()),
			}
			wireOther := tr.wire.Clone()
			wireOther.Del("Authorization")
			seen["other outgoing headers"] = fmt.Sprint(wireOther)
			for where, text := range seen {
				if strings.Contains(text, plain) {
					t.Errorf("plaintext credential leaked into %s: %s", where, text)
				}
			}
			if strings.Contains(r.URL, egress.PlaceholderKey) || strings.Contains(fmt.Sprint(tr.wire), egress.PlaceholderKey) {
				t.Errorf("placeholder still outgoing: url=%s header=%v", r.URL, tr.wire)
			}
			if slot.Query != "" && !strings.HasSuffix(r.URL, "?alt=sse") {
				t.Errorf("url = %s, want only the placeholder parameter removed", r.URL)
			}
		})
	}
}
