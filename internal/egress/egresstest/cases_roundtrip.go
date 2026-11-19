package egresstest

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
)

// bearerTemplate bounds its request to the origin of url, as a channel's
// base URL bounds the SDK's request.
func bearerTemplate(url string) egress.RequestTemplate {
	return egress.RequestTemplate{
		ID:    kernel.RequestID("egresstest-rt"),
		Bound: origin(url),
		Auth:  egress.Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret("sk-egresstest")},
		Slot:  egress.AuthSlot{Header: "Authorization", Prefix: "Bearer "},
	}
}

func sdkRequest(t *testing.T, url, auth string) *http.Request {
	t.Helper()
	hr, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(`{"model":"egresstest"}`))
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		hr.Header.Set("Authorization", auth)
	}
	return hr
}

// roundTripper checks the RoundTripper guarantees (seam guarantee 14)
// against the provider; they do not depend on Caps.
func roundTripper(t *testing.T, p Provider) {
	t.Run("PlaceholderRequired", func(t *testing.T) {
		u := newUpstream(t, chunkedHandler)
		s, tg := p.New(t)
		var obs egress.Observation
		_, err := egress.RoundTripper(s, tg, bearerTemplate(u.URL), &obs).RoundTrip(sdkRequest(t, u.URL, "Bearer sk-leaked"))
		wantError(t, err, egress.KindBlocked, false, "")
		if u.accepts.Load() != 0 || obs.Sent {
			t.Fatalf("accepts=%d obs=%+v, want nothing sent", u.accepts.Load(), &obs)
		}
	})
	t.Run("PlaceholderNotLeaked", func(t *testing.T) {
		rec := &recorder{}
		u := newUpstream(t, rec.handler)
		s, tg := p.New(t)
		resp, err := egress.RoundTripper(s, tg, bearerTemplate(u.URL), nil).RoundTrip(sdkRequest(t, u.URL, "Bearer "+egress.PlaceholderKey))
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		dump, h := rec.only(t)
		if strings.Contains(dump, egress.PlaceholderKey) || h.Get("Authorization") != "Bearer sk-egresstest" {
			t.Fatalf("upstream saw:\n%s", dump)
		}
	})
	t.Run("OneRoundTripPerBinding", func(t *testing.T) {
		u := newUpstream(t, chunkedHandler)
		s, tg := p.New(t)
		rt := egress.RoundTripper(s, tg, bearerTemplate(u.URL), nil)
		resp, err := rt.RoundTrip(sdkRequest(t, u.URL, "Bearer "+egress.PlaceholderKey))
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		_, err = rt.RoundTrip(sdkRequest(t, u.URL, "Bearer "+egress.PlaceholderKey))
		if !errors.Is(err, egress.ErrBindingUsed) || !egress.NotSent(err) {
			t.Fatalf("second RoundTrip err = %v", err)
		}
		if n := u.hits.Load(); n != 1 {
			t.Fatalf("upstream hits = %d, want 1", n)
		}
	})
	t.Run("RedirectReturnedAsIs", func(t *testing.T) {
		p.NotApplicable.Need(t, "RawRedirect", p.Caps.RawRedirect)
		u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusTemporaryRedirect)
		})
		s, tg := p.New(t)
		resp, err := egress.RoundTripper(s, tg, bearerTemplate(u.URL), nil).RoundTrip(sdkRequest(t, u.URL, "Bearer "+egress.PlaceholderKey))
		if err != nil || resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != "https://elsewhere.example/" {
			t.Fatalf("resp=%v err=%v, want raw 307", resp, err)
		}
		resp.Body.Close()
	})
	t.Run("ErrBodyMirrored", func(t *testing.T) {
		body := bytes.Repeat([]byte("x"), egress.MaxErrBody+100)
		u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "11")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write(body)
		})
		s, tg := p.New(t)
		var obs egress.Observation
		resp, err := egress.RoundTripper(s, tg, bearerTemplate(u.URL), &obs).RoundTrip(sdkRequest(t, u.URL, "Bearer "+egress.PlaceholderKey))
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("SDK body %d bytes err %v, want all %d", len(got), err, len(body))
		}
		if !obs.Sent || obs.Status != 429 || obs.RetryAfter != "11" || !bytes.Equal(obs.ErrBody, body[:egress.MaxErrBody]) {
			t.Fatalf("obs: sent=%v status=%d retry=%q errBody=%d", obs.Sent, obs.Status, obs.RetryAfter, len(obs.ErrBody))
		}
	})
}
