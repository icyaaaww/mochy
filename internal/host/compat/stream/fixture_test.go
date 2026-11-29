package stream

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// log builds a stream chunk by chunk with consecutive seqs.
type log struct {
	t     *testing.T
	gen   int64
	round int
	cs    []domain.Chunk
}

func newLog(t *testing.T) *log { return &log{t: t} }

func (l *log) add(c domain.Chunk) *log {
	c.Seq, c.Gen, c.Round = int64(len(l.cs)+1), l.gen, l.round
	l.cs = append(l.cs, c)
	return l
}

func (l *log) genStart(gen int64, round int) *log {
	l.gen, l.round = gen, round
	return l.add(domain.Chunk{Kind: domain.ChunkGenStart})
}

func (l *log) openRound(round int, after kernel.NodeID) *log {
	l.round = round
	return l.add(domain.Chunk{Kind: domain.ChunkRound, After: after})
}

func (l *log) ev(evs ...runevent.Event) *log {
	for _, ev := range evs {
		b, err := json.Marshal(ev)
		if err != nil {
			l.t.Fatal(err)
		}
		l.add(domain.Chunk{Kind: domain.ChunkData, Payload: b})
	}
	return l
}

func (l *log) custom(name string, v any) *log {
	ev, err := runevent.NewCustom(name, v)
	if err != nil {
		l.t.Fatal(err)
	}
	return l.ev(ev)
}

func (l *log) seal(o domain.Outcome) *log {
	return l.add(domain.Chunk{Kind: domain.ChunkSeal, Outcome: o})
}

func (l *log) head() domain.StreamHead { return domain.Fold(l.cs, nil) }

// follower is execution's Follow over the log, resolved with domain.Resume
// as execution/app does: chunks from liveFrom on come as Live, and failAt,
// when set, fails the sequence before that seq.
type follower struct {
	l        *log
	liveFrom int64
	failAt   int64
	from     []kernel.Cursor
	read     int
}

var errRead = errors.New("read failed")

func (f *follower) follow(_ context.Context, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
	f.from = append(f.from, cur)
	return func(yield func(execapp.FollowItem, error) bool) {
		h := f.l.head()
		plan, err := domain.Resume(cur, h)
		if err != nil {
			yield(execapp.FollowItem{}, err)
			return
		}
		if plan.Mode != domain.ResumeRead {
			return
		}
		for _, c := range f.l.cs[plan.FromSeq-1:] {
			f.read++
			if f.failAt != 0 && c.Seq >= f.failAt {
				yield(execapp.FollowItem{}, errRead)
				return
			}
			live := f.liveFrom != 0 && c.Seq >= f.liveFrom
			if !yield(execapp.FollowItem{Reset: c.Kind == domain.ChunkGenStart, Round: c.Round, Chunk: &c, Live: live}, nil) {
				return
			}
		}
	}
}

// frame is one SSE event of a response: id is -1 without an id line.
type frame struct {
	id int64
	ev map[string]any
}

func (f frame) typ() string  { s, _ := f.ev["type"].(string); return s }
func (f frame) name() string { s, _ := f.ev["name"].(string); return s }

func (f frame) is(typ string) bool {
	return f.typ() == typ || (f.typ() == "CUSTOM" && f.name() == typ)
}

// parse reads the frames of an SSE body; keepalive comments are skipped.
func parse(t *testing.T, body string) []frame {
	t.Helper()
	var out []frame
	cur := frame{id: -1}
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur.ev != nil {
				out = append(out, cur)
			}
			cur = frame{id: -1}
		case strings.HasPrefix(line, "id: "):
			id, err := strconv.ParseInt(strings.TrimPrefix(line, "id: "), 10, 64)
			if err != nil {
				t.Fatalf("id line %q", line)
			}
			cur.id = id
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.ev); err != nil {
				t.Fatalf("data line %q: %v", line, err)
			}
		}
	}
	return out
}

var started = Started{Thread: "t1", Run: "run-1", Session: "b1", Agent: "builtin:chat", AgentName: "Chat", Mode: "chat", Model: "M"}

// serve runs Serve and returns its frames and whether it aborted the
// connection.
func serve(t *testing.T, p Plan, f *follower) (frames []frame, aborted bool) {
	t.Helper()
	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if v := recover(); v != nil {
				if v != http.ErrAbortHandler {
					panic(v)
				}
				aborted = true
			}
		}()
		Serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), started, p, f.follow)
	}()
	return parse(t, rec.Body.String()), aborted
}

// types lists the frames as type or CUSTOM name, with ids.
func types(fs []frame) string {
	var b strings.Builder
	for _, f := range fs {
		n := f.typ()
		if n == "CUSTOM" {
			n = f.name()
		}
		if f.id >= 0 {
			n += "#" + strconv.FormatInt(f.id, 10)
		}
		b.WriteString(n + " ")
	}
	return strings.TrimSpace(b.String())
}
