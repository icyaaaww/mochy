package sse_test

import (
	"context"
	"errors"
	"io"
	"iter"
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

var errStore = errors.New("store read failed")

// failing yields the items of its stream after the first n, then errStore.
type failing struct {
	*stream
	n int
}

func (f failing) Follow(ctx context.Context, p kernel.Principal, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[app.FollowItem, error] {
	return func(yield func(app.FollowItem, error) bool) {
		i := 0
		for it, err := range f.stream.Follow(ctx, p, id, cur) {
			if i == f.n {
				yield(app.FollowItem{}, errStore)
				return
			}
			i++
			if !yield(it, err) || err != nil {
				return
			}
		}
	}
}

// served runs handle and returns what it panicked with.
func served(ctx context.Context, f interface {
	GetStatus(context.Context, kernel.Principal, kernel.ExecID) (app.StatusView, error)
	Follow(context.Context, kernel.Principal, kernel.ExecID, kernel.Cursor) iter.Seq2[app.FollowItem, error]
}, w http.ResponseWriter) (p any) {
	defer func() { p = recover() }()
	handle(ctx, f, w)
	return nil
}

// A Follow error after one chunk drops the connection with no terminal
// event: the execution is still running.
func TestFollowErrorAbortsWithoutTerminalEvent(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"), text(1, 1, "b"))
	w := newRecorder()
	if p := served(context.Background(), failing{s, 2}, w); p != http.ErrAbortHandler {
		t.Fatalf("panic = %v, want http.ErrAbortHandler", p)
	}
	all := strings.Join(w.snapshot(), "")
	if !strings.Contains(all, "id: 1.2") || strings.Contains(all, "id: 1.3") {
		t.Fatalf("frames %q, want up to the second chunk", all)
	}
	if strings.Contains(all, "RUN_ERROR") || strings.Contains(all, "RUN_FINISHED") {
		t.Fatalf("terminal event written to a lost stream: %q", all)
	}
}

func TestShutdownAbortsAndClientCancelReturns(t *testing.T) {
	cases := []struct {
		name  string
		cause error
		abort bool
	}{
		{"server closed", http.ErrServerClosed, true},
		{"client cancel", context.Canceled, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newStream()
			s.add(genStart(1, 1))
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(c.cause)
			if p := served(ctx, s, newRecorder()); (p == http.ErrAbortHandler) != c.abort || p != nil && p != http.ErrAbortHandler {
				t.Fatalf("panic = %v, want abort %v", p, c.abort)
			}
		})
	}
}

// Through a real server the client of a lost stream reads an unexpected
// EOF, never a 500 body.
func TestLostStreamIsUnexpectedEOF(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"))
	srv := serve(t, failing{s, 1})
	req, _ := http.NewRequest("GET", srv.URL+"/v1/executions/t1/events", nil)
	req.Header.Set("X-Owner", "o1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("status %d, read err %v, want 200 and unexpected EOF", resp.StatusCode, err)
	}
	if strings.Contains(string(body), "Internal Server Error") || strings.Contains(string(body), "RUN_ERROR") {
		t.Fatalf("body %q", body)
	}
}

// A Round chunk writes nothing; the next chunk keeps its own id.
func TestRoundChunkIsSilent(t *testing.T) {
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"), domain.Chunk{Gen: 1, Round: 2, Kind: domain.ChunkRound, After: "n1"},
		text(1, 2, "b"), seal(1, 2, domain.Outcome{Status: domain.Completed}))
	_, next := open(t, context.Background(), serve(t, s), "")
	want := protocolFrame + "1.1|" + resetOf(1) + "\n1.2|" + textA + "\n1.4|" + textB + "\n1.5|" + done + "\n"
	if got := render(readAll(next)); got != want {
		t.Fatalf("frames:\n%s\nwant:\n%s", got, want)
	}
}
