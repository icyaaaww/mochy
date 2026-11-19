package identitytest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
)

// Run runs the contract cases against the provider f builds.
func Run(t *testing.T, f Fixture) {
	cases := []struct {
		name string
		run  func(t *testing.T, e Env)
	}{
		{"valid_round_trip", validRoundTrip},
		{"missing_credential_rejected", missingCredentialRejected},
		{"ambient_credential_ignored", ambientCredentialIgnored},
		{"no_set_cookie", noSetCookie},
		{"browser_grant", browserGrant},
		{"tampered_or_expired_rejected", tamperedOrExpiredRejected},
		{"invalid_rejected", invalidRejected},
		{"backend_unavailable_undetermined", backendUnavailableUndetermined},
		{"error_classification_closed", errorClassificationClosed},
		{"ctx_cancel_prompt", ctxCancelPrompt},
		{"concurrent_safe", concurrentSafe},
		{"cross_instance", crossInstance},
		{"logout_revokes", logoutRevokes},
		{"no_secret_leak", noSecretLeak},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := f(t)
			if e.Provider == nil || e.Request == nil || e.Issue == nil {
				t.Fatal("fixture must set Provider, Request and Issue")
			}
			e.NotApplicable.Known(t, capabilities...)
			c.run(t, e)
		})
	}
}

// callTimeout bounds every Authenticate call so a hanging provider fails
// the case instead of the whole test binary.
const callTimeout = 10 * time.Second

type outcome struct {
	ext identity.External
	err error
}

// class names the outcome; "unclassified" means the error matched neither
// sentinel or both.
func (o outcome) class() string {
	rej, und := errors.Is(o.err, identity.ErrRejected), errors.Is(o.err, identity.ErrUndetermined)
	switch {
	case o.err == nil:
		return "ok"
	case rej && !und:
		return "rejected"
	case und && !rej:
		return "undetermined"
	}
	return "unclassified"
}

// key is what a call means for determinism: who on success, the class on failure.
func (o outcome) key() string {
	if o.err == nil {
		return "ok:" + o.ext.Issuer + "\x00" + o.ext.Subject
	}
	return o.class()
}

func authenticate(p identity.Authenticator, r *http.Request) outcome {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	ext, err := p.Authenticate(ctx, r)
	return outcome{ext, err}
}

func withBearer(r *http.Request, token string) *http.Request {
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func expect(t *testing.T, what string, o outcome, want string) {
	t.Helper()
	if got := o.class(); got != want {
		t.Fatalf("%s: got %s (ext %+v, err %v), want %s", what, got, o.ext, o.err, want)
	}
	if want != "ok" && o.ext != (identity.External{}) {
		t.Fatalf("%s: failed call returned a non-zero External %+v", what, o.ext)
	}
}

// tamper changes the middle character of token's last '.'-separated segment
// (a JWT's signature), keeping the alphabet so it still parses. The middle,
// not the end, because the last base64 character may hold only padding bits.
func tamper(token string) string {
	start := strings.LastIndexByte(token, '.') + 1
	if start == len(token) {
		return token + "A"
	}
	b := []byte(token)
	i := start + (len(b)-start)/2
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	return string(b)
}

func containsAny(s string, secrets []string) (string, bool) {
	for _, v := range secrets {
		if v != "" && strings.Contains(s, v) {
			return v, true
		}
	}
	return "", false
}
