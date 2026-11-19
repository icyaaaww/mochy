package sse_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/execution/sse"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// stream is a fake Follower over one stream "t1" of owner o1. Follow
// resolves the cursor with domain.Resume as the service does, yields up
// to the tail and then waits for more chunks or ctx.
type stream struct {
	mu     sync.Mutex
	chunks []domain.Chunk
	grew   chan struct{}
}

func newStream() *stream { return &stream{grew: make(chan struct{})} }

func (s *stream) add(cs ...domain.Chunk) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range cs {
		c.Seq = int64(len(s.chunks) + 1)
		s.chunks = append(s.chunks, c)
	}
	close(s.grew)
	s.grew = make(chan struct{})
}

func (s *stream) GetStatus(_ context.Context, p kernel.Principal, id kernel.ExecID) (app.StatusView, error) {
	if id != "t1" || p.Owner != "o1" {
		return app.StatusView{}, app.ErrNotFound
	}
	return app.StatusView{ID: id, Branch: "b1", RootRun: "r1"}, nil
}

func (s *stream) Follow(ctx context.Context, _ kernel.Principal, _ kernel.ExecID, cur kernel.Cursor) iter.Seq2[app.FollowItem, error] {
	return func(yield func(app.FollowItem, error) bool) {
		for {
			s.mu.Lock()
			cs, grew := append([]domain.Chunk(nil), s.chunks...), s.grew
			s.mu.Unlock()
			var control []domain.Chunk
			for _, c := range cs {
				if c.Control() {
					control = append(control, c)
				}
			}
			h := domain.Fold(control, &cs[len(cs)-1])
			plan, err := domain.Resume(cur, h)
			if errors.Is(err, domain.ErrInvalidCursor) {
				if !yield(app.FollowItem{Reset: true}, nil) {
					return
				}
				cur = kernel.Cursor{}
				continue
			}
			switch plan.Mode {
			case domain.ResumeDone:
				return
			case domain.ResumeWait:
				select {
				case <-grew:
					continue
				case <-ctx.Done():
					yield(app.FollowItem{}, ctx.Err())
					return
				}
			}
			for _, c := range cs[plan.FromSeq-1:] {
				if !yield(app.FollowItem{Reset: c.Kind == domain.ChunkGenStart, Round: c.Round, Chunk: &c}, nil) {
					return
				}
				cur = kernel.Cursor{Gen: c.Gen, Offset: c.Seq}
			}
		}
	}
}

func text(gen int64, round int, delta string) domain.Chunk {
	b, _ := json.Marshal(agui.NewTextMessageContent("m1", delta))
	return domain.Chunk{Gen: gen, Round: round, Kind: domain.ChunkData, Payload: b}
}

func genStart(gen int64, round int) domain.Chunk {
	return domain.Chunk{Gen: gen, Round: round, Kind: domain.ChunkGenStart}
}

func seal(gen int64, round int, o domain.Outcome) domain.Chunk {
	return domain.Chunk{Gen: gen, Round: round, Kind: domain.ChunkSeal, Outcome: o}
}

func serve(t *testing.T, f sse.Follower) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	sse.Register(mux, f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("X-Owner"); o != "" {
			r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: kernel.OwnerID(o)}))
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// frame is one parsed SSE event.
type frame struct {
	id   string
	data string
}

// open connects as o1 with lastID and returns the status and a frame reader.
func open(t *testing.T, ctx context.Context, srv *httptest.Server, lastID string) (int, func() (frame, bool)) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/executions/t1/events", nil)
	req.Header.Set("X-Owner", "o1")
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode == 200 && ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	return resp.StatusCode, func() (frame, bool) {
		var f frame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "" && f.data != "":
				return f, true
			case strings.HasPrefix(line, "id: "):
				f.id = line[4:]
			case strings.HasPrefix(line, "data: "):
				f.data += line[6:]
			}
		}
		return f, false
	}
}

func readN(t *testing.T, next func() (frame, bool), n int) []frame {
	t.Helper()
	var fs []frame
	for range n {
		f, ok := next()
		if !ok {
			t.Fatalf("stream ended after %d frames, want %d", len(fs), n)
		}
		fs = append(fs, f)
	}
	return fs
}

func readAll(next func() (frame, bool)) []frame {
	var fs []frame
	for f, ok := next(); ok; f, ok = next() {
		fs = append(fs, f)
	}
	return fs
}

// render is the frames as "id|data" lines, for exact comparison.
func render(fs []frame) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(f.id + "|" + f.data + "\n")
	}
	return b.String()
}

const protocolFrame = `|{"type":"CUSTOM","name":"protocol","value":{"version":2}}` + "\n"

const (
	textA = `{"type":"TEXT_MESSAGE_CONTENT","messageId":"m1","delta":"a"}`
	textB = `{"type":"TEXT_MESSAGE_CONTENT","messageId":"m1","delta":"b"}`
	textC = `{"type":"TEXT_MESSAGE_CONTENT","messageId":"m1","delta":"c"}`
	reset = `{"type":"CUSTOM","name":"round_reset","value":{"round":%d}}`
	done  = `{"type":"RUN_FINISHED","threadId":"b1","runId":"r1"}`
)

func resetOf(round int) string { return fmt.Sprintf(reset, round) }

// TestResumeNoLossNoDup: a client that drops mid-stream and reconnects
// with the last id it saw gets every chunk exactly once.
func TestResumeNoLossNoDup(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"), text(1, 1, "b"))
	srv := serve(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	code, next := open(t, ctx, srv, "")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	first := readN(t, next, 4)
	cancel()
	want := protocolFrame + "1.1|" + resetOf(1) + "\n1.2|" + textA + "\n1.3|" + textB + "\n"
	if got := render(first); got != want {
		t.Fatalf("first connection:\n%s\nwant:\n%s", got, want)
	}

	s.add(text(1, 1, "c"), seal(1, 1, domain.Outcome{Status: domain.Completed}))
	_, next = open(t, context.Background(), srv, first[3].id)
	want = protocolFrame + "1.4|" + textC + "\n1.5|" + done + "\n"
	if got := render(readAll(next)); got != want {
		t.Fatalf("after reconnect:\n%s\nwant:\n%s", got, want)
	}
}

// TestGenChangeRoundReset: a reader of the old gen, whether it saw only
// durable chunks or also a live chunk the new gen overwrote, gets
// round_reset of the restarted round and then the new gen's output.
func TestGenChangeRoundReset(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"), genStart(2, 1), text(2, 1, "b"),
		seal(2, 1, domain.Outcome{Status: domain.Failed, FailureKind: agui.FailureUnavailable, Reason: "down"}))
	srv := serve(t, s)
	want := protocolFrame + "2.3|" + resetOf(1) + "\n2.4|" + textB +
		"\n2.5|" + `{"type":"RUN_ERROR","code":"unavailable","message":"down"}` + "\n"
	for _, last := range []string{"1.2", "1.3"} {
		_, next := open(t, context.Background(), srv, last)
		if got := render(readAll(next)); got != want {
			t.Errorf("from %s:\n%s\nwant:\n%s", last, got, want)
		}
	}
}

// TestGenStartThatKeepsOutputNamesIt: a gen that replaced output kept in
// history starts with a reset that names the node holding it; a plain gen
// start stays an unnamed reset.
func TestGenStartThatKeepsOutputNamesIt(t *testing.T) {
	s := newStream()
	kept := genStart(2, 1)
	kept.Kept = "old"
	s.add(genStart(1, 1), text(1, 1, "a"), kept, text(2, 1, "b"), seal(2, 1, domain.Outcome{Status: domain.Completed}))
	srv := serve(t, s)
	_, next := open(t, context.Background(), srv, "1.2")
	want := protocolFrame + "2.3|" + `{"type":"CUSTOM","name":"round_reset","value":{"round":1,"message_id":"old","preserved":true}}` +
		"\n2.4|" + textB + "\n2.5|" + done + "\n"
	if got := render(readAll(next)); got != want {
		t.Fatalf("kept reset:\n%s\nwant:\n%s", got, want)
	}
}

// TestUnknownCursorReplays: a cursor that names no chunk replays from zero
// after a round_reset(0) without id.
func TestUnknownCursorReplays(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"), seal(1, 1, domain.Outcome{Status: domain.Cancelled}))
	srv := serve(t, s)
	_, next := open(t, context.Background(), srv, "9.99")
	want := protocolFrame + "|" + resetOf(0) + "\n1.1|" + resetOf(1) + "\n1.2|" + textA + "\n1.3|" + done + "\n"
	if got := render(readAll(next)); got != want {
		t.Fatalf("replay:\n%s\nwant:\n%s", got, want)
	}
}

func TestErrors(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1))
	srv := serve(t, s)
	cases := []struct {
		name, path, owner, last string
		code                    int
	}{
		{"missing", "/v1/executions/nope/events", "o1", "", 404},
		{"another owner", "/v1/executions/t1/events", "o2", "", 404},
		{"no principal", "/v1/executions/t1/events", "", "", 401},
		{"bad id", "/v1/executions/a%20b/events", "o1", "", 400},
		{"malformed cursor", "/v1/executions/t1/events", "o1", "x", 400},
		{"negative cursor", "/v1/executions/t1/events", "o1", "-1.2", 400},
	}
	for _, c := range cases {
		req, _ := http.NewRequest("GET", srv.URL+c.path, nil)
		if c.owner != "" {
			req.Header.Set("X-Owner", c.owner)
		}
		if c.last != "" {
			req.Header.Set("Last-Event-ID", c.last)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != c.code {
			t.Errorf("%s: %d, want %d", c.name, resp.StatusCode, c.code)
		}
	}
}

func TestParseCursor(t *testing.T) {
	cases := []struct {
		in   string
		want kernel.Cursor
		ok   bool
	}{
		{"", kernel.Cursor{}, true},
		{"3.17", kernel.Cursor{Gen: 3, Offset: 17}, true},
		{"0.0", kernel.Cursor{}, true},
		{"3", kernel.Cursor{}, false},
		{"a.1", kernel.Cursor{}, false},
		{"1.-1", kernel.Cursor{}, false},
	}
	for _, c := range cases {
		got, err := sse.ParseCursor(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("ParseCursor(%q) = %v, %v", c.in, got, err)
		}
		if c.ok && c.in != "" && sse.FormatCursor(got) != c.in {
			t.Errorf("FormatCursor(%v) = %q", got, sse.FormatCursor(got))
		}
	}
}
