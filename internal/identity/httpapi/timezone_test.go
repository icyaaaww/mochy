package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/identity/httpapi"
)

// A zone the embedded tzdata does not carry is 400; a write that loses
// its version race twice is 409, once is retried and stored.
func TestTimeZoneStatuses(t *testing.T) {
	mw, profiles, accts := services(t)
	h := mw(httpapi.TimeZone(profiles))
	for _, c := range []struct {
		body   string
		racing int
		want   int
		substr string
	}{
		{`{"time_zone":""}`, 0, http.StatusBadRequest, "IANA"},
		{`{"time_zone":"asia/shanghai"}`, 0, http.StatusBadRequest, "IANA"},
		{`{"time_zone":"posixrules"}`, 0, http.StatusBadRequest, "IANA"},
		{`{"time_zone":"Asia/Shanghai"}`, 0, http.StatusOK, `{"time_zone":"Asia/Shanghai"}`},
		{`{"time_zone":"Europe/London"}`, 2, http.StatusConflict, "try again"},
		{`{"time_zone":"Europe/London"}`, 1, http.StatusOK, `{"time_zone":"Europe/London"}`},
	} {
		accts.mu.Lock()
		accts.racing = c.racing
		accts.mu.Unlock()
		w := do(h, http.MethodPut, httpapi.TimeZonePath, "u2", strings.NewReader(c.body), "application/json")
		if w.Code != c.want || !strings.Contains(w.Body.String(), c.substr) {
			t.Fatalf("%s racing %d = %d %s; want %d with %q", c.body, c.racing, w.Code, w.Body, c.want, c.substr)
		}
	}
	if w := do(h, http.MethodGet, httpapi.TimeZonePath, "u2", nil, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"Europe/London"`) {
		t.Fatalf("read back %d %s", w.Code, w.Body)
	}
}
