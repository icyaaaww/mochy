package identitytest

import (
	"fmt"
	"testing"
)

func noSecretLeak(t *testing.T, e Env) {
	token := e.Issue(t)
	secrets := append([]string{token, tamper(token)}, e.Secrets...)
	check := func(what string, o outcome) {
		t.Helper()
		if v, ok := containsAny(fmt.Sprint(o.err), secrets); o.err != nil && ok {
			t.Fatalf("%s: error %q contains secret %q", what, o.err, v)
		}
		if v, ok := containsAny(fmt.Sprintf("%+v", o.ext), secrets); ok {
			t.Fatalf("%s: External %+v contains secret %q", what, o.ext, v)
		}
	}

	check("valid", authenticate(e.Provider, withBearer(e.Request(), token)))
	for name, r := range failingRequests(t, e, token) {
		check(name, authenticate(e.Provider, r))
	}
	if e.NotApplicable.Has(t, "Expire", e.Expire != nil) {
		e.Expire(t)
		check("expired", authenticate(e.Provider, withBearer(e.Request(), token)))
	}
	if e.NotApplicable.Has(t, "Break", e.Break != nil) {
		e.Break(t)
		check("backend down", authenticate(e.Provider, withBearer(e.Request(), token)))
	}
	if !e.NotApplicable.Has(t, "Logs", e.Logs != nil) {
		return
	}
	if v, ok := containsAny(e.Logs(), secrets); ok {
		t.Fatalf("logs contain secret %q", v)
	}
}
