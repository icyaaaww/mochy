package fakeoai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

const wait = 5 * time.Second

func reached(t *testing.T, g *Gate) {
	t.Helper()
	select {
	case <-g.Reached():
	case <-time.After(wait):
		t.Fatal("handler never reached the gate")
	}
}

func TestGateHoldsStreamUntilReleased(t *testing.T) {
	g := NewGate()
	s := New(t, Reply{Content: []string{"a", "b"}, Hold: g, HoldBefore: 2})
	sse := newSSE(post(t, s, streamBody, nil).Body)
	for _, want := range []string{"", "a"} {
		d, err := sse.next()
		if err != nil {
			t.Fatal(err)
		}
		if c := deltaOf(t, d).Content; c == nil || *c != want {
			t.Fatalf("delta %q, want content %q", d, want)
		}
	}
	reached(t, g)
	got := make(chan string, 1)
	go func() {
		d, _ := sse.next()
		got <- d
	}()
	select {
	case d := <-got:
		t.Fatalf("read %q while held", d)
	case <-time.After(50 * time.Millisecond):
	}
	g.Release()
	g.Release()
	select {
	case d := <-got:
		if c := deltaOf(t, d).Content; c == nil || *c != "b" {
			t.Fatalf("after release got %q, want b", d)
		}
	case <-time.After(wait):
		t.Fatal("stream did not continue after release")
	}
	rest, err := sse.readAll()
	if err != nil || len(rest) != 2 || rest[1] != "[DONE]" {
		t.Fatalf("rest %q err %v", rest, err)
	}
}

func TestGateHoldsBeforeDone(t *testing.T) {
	g := NewGate()
	s := New(t, Reply{Content: []string{"a"}, Hold: g, HoldBefore: 3})
	sse := newSSE(post(t, s, streamBody, nil).Body)
	for range 3 {
		if _, err := sse.next(); err != nil {
			t.Fatal(err)
		}
	}
	reached(t, g)
	g.Release()
	if d, err := sse.next(); err != nil || d != "[DONE]" {
		t.Fatalf("got %q %v, want [DONE]", d, err)
	}
}

func TestGateHoldsNonStreamAndErrorReplies(t *testing.T) {
	for _, r := range []Reply{Text("ok"), RateLimited("1")} {
		g := NewGate()
		r.Hold = g
		s := New(t, r)
		status := make(chan int, 1)
		go func() {
			resp, err := s.Client().Post(s.URL()+"/chat/completions", "application/json", strings.NewReader(nonStream))
			if err != nil {
				status <- -1
				return
			}
			resp.Body.Close()
			status <- resp.StatusCode
		}()
		reached(t, g)
		select {
		case st := <-status:
			t.Fatalf("answered %d while held", st)
		case <-time.After(50 * time.Millisecond):
		}
		g.Release()
		if st := <-status; st != max(r.Status, 200) {
			t.Errorf("status %d, want %d", st, max(r.Status, 200))
		}
	}
}

func TestHeldGateAbandoned(t *testing.T) {
	t.Run("client cancels", func(t *testing.T) {
		g := NewGate()
		s := New(t, Reply{Content: []string{"a"}, Hold: g})
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL()+"/chat/completions", strings.NewReader(streamBody))
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		reached(t, g)
		cancel()
		// No response is owed after the client leaves; this must not race or deadlock.
	})
	t.Run("server closes", func(t *testing.T) {
		g := NewGate()
		s := New(t, Reply{Hold: g})
		done := make(chan error, 1)
		go func() {
			resp, err := s.Client().Post(s.URL()+"/chat/completions", "application/json", strings.NewReader(nonStream))
			if err == nil {
				resp.Body.Close()
			}
			done <- err
		}()
		reached(t, g)
		closed := make(chan struct{})
		go func() { s.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(wait):
			t.Fatal("Close hung on a held gate")
		}
		<-done
	})
}

func TestModels(t *testing.T) {
	s := New(t)
	list := func() (int, []string) {
		resp, err := s.Client().Get(s.URL() + "/models")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body struct {
			Object string `json:"object"`
			Data   []struct {
				ID     string `json:"id"`
				Object string `json:"object"`
			} `json:"data"`
		}
		json.NewDecoder(resp.Body).Decode(&body)
		var ids []string
		for _, m := range body.Data {
			ids = append(ids, m.ID)
		}
		return resp.StatusCode, ids
	}
	if st, ids := list(); st != 200 || len(ids) != 0 {
		t.Errorf("empty list: %d %v", st, ids)
	}
	s.SetModels("gpt-a", "gpt-b")
	if st, ids := list(); st != 200 || strings.Join(ids, ",") != "gpt-a,gpt-b" {
		t.Errorf("list: %d %v", st, ids)
	}
	s.SetModelsError(Fail(http.StatusUnauthorized, "bad key"))
	if st, _ := list(); st != 401 {
		t.Errorf("error: status %d, want 401", st)
	}
	s.SetModels("gpt-c")
	if st, ids := list(); st != 200 || strings.Join(ids, ",") != "gpt-c" {
		t.Errorf("after reset: %d %v", st, ids)
	}
}
