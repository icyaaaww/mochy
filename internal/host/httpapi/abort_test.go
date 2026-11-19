package httpapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/compat/stream"
)

func TestLostStreamThroughHostChainIsUnexpectedEOF(t *testing.T) {
	c := Config{Identity: provider{}, Rest: tag("rest"), Stream: tag("stream"), Drain: make(chan struct{})}
	c.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stream.Serve(w, r, stream.Started{Run: "lost-run"}, stream.Plan{Lost: true, Resumed: true, ResumeOffset: 5}, nil)
	})
	srv := httptest.NewServer(New(c))
	defer srv.Close()
	req := httptest.NewRequest("GET", srv.URL+"/api/v1/sessions/branch/events", nil)
	req.RequestURI = ""
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("stream read = %v, body %s", err, b)
	}
	if !strings.Contains(string(b), `"type":"RUN_STARTED"`) || strings.Contains(string(b), "RUN_FINISHED") || strings.Contains(string(b), "RUN_ERROR") {
		t.Fatalf("frames %s", b)
	}
}
