package kit

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestErrorBody(t *testing.T) {
	cases := []struct {
		code   string
		err    error
		status int
		msg    string
		logged bool
	}{
		{CodeNotFound, errors.New("no such route"), 404, "no such route", false},
		{CodeRunConflict, errors.New("run belongs to another user"), 409, "run belongs to another user", false},
		{CodeInboxNotPending, errors.New("delivered"), 409, "delivered", false},
		{CodeInboxCapacity, errors.New("full"), 429, "full", false},
		{CodeForbidden, errors.New("not yours"), 403, "not yours", false},
		{"INVALID_ANSWER", errors.New("bad"), 400, "bad", false},
		{CodeServiceUnavailable, errors.New("draining"), 503, "draining", true},
		{CodeInternal, errors.New("pq: connection refused"), 500, "internal error", true},
		{"SOMETHING_NEW", errors.New("x"), 500, "internal error", true},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			var logs bytes.Buffer
			rec := httptest.NewRecorder()
			Error(rec, slog.New(slog.NewTextHandler(&logs, nil)), c.code, c.err)
			if rec.Code != c.status || rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("status %d type %q, want %d json", rec.Code, rec.Header().Get("Content-Type"), c.status)
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body) != 2 || body["code"] != c.code || body["error"] != c.msg {
				t.Fatalf("body %v, want code %s error %q", body, c.code, c.msg)
			}
			if got := strings.Contains(logs.String(), c.err.Error()); got != c.logged {
				t.Fatalf("logged %v, want %v: %s", got, c.logged, logs.String())
			}
		})
	}
}

func TestIDs(t *testing.T) {
	if b, err := Session("b-1"); err != nil || b != "b-1" {
		t.Fatalf("Session: %q %v", b, err)
	}
	if tr, err := Thread("t_1"); err != nil || tr != "t_1" {
		t.Fatalf("Thread: %q %v", tr, err)
	}
	for _, bad := range []string{"", "a/b", "a:b", strings.Repeat("x", kernel.MaxIDLen+1)} {
		if _, err := Session(bad); !errors.Is(err, kernel.ErrInvalidID) {
			t.Errorf("Session(%q): %v, want ErrInvalidID", bad, err)
		}
		if _, err := Thread(bad); !errors.Is(err, kernel.ErrInvalidID) {
			t.Errorf("Thread(%q): %v, want ErrInvalidID", bad, err)
		}
	}
}

// The runId is the key as given (old internal/api/chat.go:340-343), also
// outside the native id syntax; an id with ':' would enter the keyspace the
// server mints (GeneratedKey, delegate:, wake:) and is refused.
func TestAdmitKey(t *testing.T) {
	for _, c := range []struct {
		id, want string
		refused  bool
	}{
		{"", "", false},
		{"run-123_x", "run-123_x", false},
		{"run 2026/11/01 é", "run 2026/11/01 é", false},
		{strings.Repeat("r", 256), strings.Repeat("r", 256), false},
		{strings.Repeat("r", 257), "", true},
		{GeneratedKey + "abc", "", true},
		{"delegate:r_1:call_1", "", true},
		{"wake:it_1", "", true},
	} {
		k, err := AdmitKey(c.id)
		if _, bad := AsInput(err); bad != c.refused || string(k) != c.want {
			t.Errorf("AdmitKey(%q) = %q, %v; want %q refused %v", c.id, k, err, c.want, c.refused)
		}
	}
}
