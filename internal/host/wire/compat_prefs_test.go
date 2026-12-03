package wire

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

type prefsBody struct {
	Experience bool `json:"experience_improvement_enabled"`
	Memory     bool `json:"memory_enabled"`
	Manual     bool `json:"manual_channel_switch"`
}

// The old /preferences routes on the assembled stack: none is the
// fallback 404; a misspelt switch is 400 and stores nothing; two
// concurrent PUTs of different switches both end true, each value in its
// owner; the stream's first frame is the snapshot and a PUT pushes one.
func TestCompatPreferences(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		for _, rt := range []struct{ method, path, body string }{
			{http.MethodGet, "/api/v1/preferences", ""},
			{http.MethodPut, "/api/v1/preferences", `{}`},
		} {
			if code, isFallback := fallback(t, p, rt.method, rt.path, rt.body); isFallback {
				t.Fatalf("%s %s = %d fallback 404", rt.method, rt.path, code)
			}
		}

		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		frames := openPrefs(t, p, ctx)
		if got := <-frames; got != (prefsBody{}) {
			t.Fatalf("first frame = %+v, want the all-off snapshot", got)
		}

		raw := putPrefs(t, p, `{"memory_enabeld":true}`, http.StatusBadRequest)
		if !strings.Contains(raw, `json: unknown field \"memory_enabeld\"`) {
			t.Fatalf("misspelt body = %s", raw)
		}
		var got prefsBody
		p.call(http.MethodGet, "/api/v1/preferences", nil, http.StatusOK, &got)
		if got != (prefsBody{}) {
			t.Fatalf("a rejected PUT changed %+v", got)
		}

		var wg sync.WaitGroup
		for _, body := range []string{`{"memory_enabled":true}`, `{"experience_improvement_enabled":true}`, `{"manual_channel_switch":true}`} {
			wg.Go(func() { putPrefs(t, p, body, http.StatusOK) })
		}
		wg.Wait()
		p.call(http.MethodGet, "/api/v1/preferences", nil, http.StatusOK, &got)
		if want := (prefsBody{true, true, true}); got != want {
			t.Fatalf("after concurrent PUTs = %+v, want %+v", got, want)
		}
		for f := range frames {
			if f == (prefsBody{true, true, true}) {
				return
			}
		}
		t.Fatal("the stream ended before it pushed the stored switches")
	})
}

func putPrefs(t *testing.T, p *compatProc, body string, want int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, p.srv.URL+"/api/v1/preferences", strings.NewReader(body))
	if err != nil {
		t.Error(err)
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := testClient.Do(req)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Errorf("PUT %s = %d %s, want %d", body, resp.StatusCode, raw, want)
	}
	return string(raw)
}

// openPrefs opens the preference stream and yields each frame's value
// until ctx ends or the stream does.
func openPrefs(t *testing.T, p *compatProc, ctx context.Context) <-chan prefsBody {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.srv.URL+"/api/v1/preferences/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := testClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		resp.Body.Close()
		t.Fatalf("GET events = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	out := make(chan prefsBody, 16)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				event = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok && event == "preferences" {
				var b prefsBody
				if json.Unmarshal([]byte(v), &b) == nil {
					out <- b
				}
			}
		}
	}()
	return out
}
