package drive

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/difftest/scenario"
)

// frame is one SSE event of the activity feed, as the recorder stores it.
func frame(t *testing.T, raw string) scenario.SSEFrame {
	t.Helper()
	return scenario.SSEFrame{Event: decodeBody([]byte(raw))}
}

func tree(version int, sessions ...string) string {
	branches := make([]string, len(sessions))
	for i, s := range sessions {
		branches[i] = fmt.Sprintf(`{"session_id":%q}`, s)
	}
	return fmt.Sprintf(`{"version":%d,"branches":[%s]}`, version, strings.Join(branches, ","))
}

func listOf(t *testing.T, raw string) map[string]any {
	t.Helper()
	m, _ := decodeBody([]byte(raw)).(map[string]any)
	return m
}

// A device shows what its frames fold to: the snapshot, then each delta
// that is newer than what it saw of that tree.
func TestShownFoldsFramesAsAClientDoes(t *testing.T) {
	tests := []struct {
		name   string
		frames []string
		want   string
	}{
		{"no frame", nil, `{}`},
		{"empty snapshot", []string{`{"snapshot":true,"activities":{}}`}, `{}`},
		{"snapshot then a delta of another tree", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(1, "a") + `}}`,
			`{"activities":{"t2":` + tree(1, "b") + `}}`,
		}, `{"t1":` + tree(1, "a") + `,"t2":` + tree(1, "b") + `}`},
		{"a newer delta replaces the tree's entries", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(1, "a", "b") + `}}`,
			`{"activities":{"t1":` + tree(2, "b") + `}}`,
		}, `{"t1":` + tree(2, "b") + `}`},
		{"an older or equal delta is ignored", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(3, "a") + `}}`,
			`{"activities":{"t1":` + tree(2, "b") + `}}`,
			`{"activities":{"t1":` + tree(3, "c") + `}}`,
		}, `{"t1":` + tree(3, "a") + `}`},
		{"a tree with no entry left is not listed", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(1, "a") + `}}`,
			`{"activities":{"t1":{"version":2,"branches":[]}}}`,
		}, `{}`},
		{"a tombstone removes the tree and fences older versions", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(1, "a") + `}}`,
			`{"activities":{"t1":{"deleted":true,"version":4,"branches":null}}}`,
			`{"activities":{"t1":` + tree(3, "late") + `}}`,
		}, `{}`},
		{"a tree can come back with a newer version", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(1, "a") + `}}`,
			`{"activities":{"t1":{"deleted":true,"version":2,"branches":null}}}`,
			`{"activities":{"t1":` + tree(3, "a") + `}}`,
		}, `{"t1":` + tree(3, "a") + `}`},
		{"a snapshot replaces the list and forgets versions", []string{
			`{"snapshot":true,"activities":{"t1":` + tree(5, "a") + `}}`,
			`{"snapshot":true,"activities":{"t2":` + tree(1, "b") + `}}`,
			`{"activities":{"t1":` + tree(1, "c") + `}}`,
		}, `{"t2":` + tree(1, "b") + `,"t1":` + tree(1, "c") + `}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var frames []scenario.SSEFrame
			for _, f := range tt.frames {
				frames = append(frames, frame(t, f))
			}
			if got, want := shown(frames), listOf(t, tt.want); !reflect.DeepEqual(got, want) {
				t.Errorf("shown %v, want %v", got, want)
			}
		})
	}
}

// feedSystem is a System over one httptest server: GET
// /v1/sessions/activity answers body, and each connection to the events
// stream gets the joining snapshot, then the frames the test sends it, so
// the test orders the two without a clock.
type feedSystem struct {
	srv *httptest.Server

	mu    sync.Mutex
	body  string
	conns []chan string
}

func newFeedSystem(t *testing.T) *feedSystem {
	t.Helper()
	f := &feedSystem{body: `{"activities":{}}`}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sessions/activity", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_, _ = w.Write([]byte(f.body))
	})
	mux.HandleFunc("/v1/sessions/activity/events", func(w http.ResponseWriter, r *http.Request) {
		mine := make(chan string, 16)
		f.mu.Lock()
		f.conns = append(f.conns, mine)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		mine <- `{"snapshot":true,"activities":{}}`
		for {
			select {
			case fr := <-mine:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", fr)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *feedSystem) setList(body string) {
	f.mu.Lock()
	f.body = body
	f.mu.Unlock()
}

// send gives frame to the n-th connection (from 0), which exists once its
// Follow returned: the snapshot Follow waits for is written after it.
func (f *feedSystem) send(n int, frame string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.conns[n] <- frame
}

func (f *feedSystem) Supports(scenario.Step) error { return nil }
func (f *feedSystem) StartServer(context.Context, ServerOpts) error {
	return nil
}
func (f *feedSystem) Signal(string, syscall.Signal) error { return nil }
func (f *feedSystem) WaitExit(string, time.Duration) (map[string]any, error) {
	return nil, nil
}
func (f *feedSystem) BaseURL(string) (string, error) { return f.srv.URL, nil }
func (f *feedSystem) Auth(string, *http.Request)     {}
func (f *feedSystem) Close()                         {}

func newExecutor(t *testing.T, sys System) *executor {
	t.Helper()
	x := &executor{ctx: context.Background(), sys: sys, streams: map[string]*stream{}, devices: map[string]*stream{}, vars: vars{},
		tr: scenario.Transcript{}}
	t.Cleanup(x.teardown)
	return x
}

func lastResult(t *testing.T, x *executor) map[string]any {
	t.Helper()
	got, _ := x.tr.Steps[len(x.tr.Steps)-1].Result.(map[string]any)
	return got
}

// Follow returns once the device has its joining snapshot, and says so.
func TestFollowWaitsForTheJoiningSnapshot(t *testing.T) {
	x := newExecutor(t, newFeedSystem(t))
	if err := x.follow(0, scenario.Follow{Feed: "dev1", Proc: "A", Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if got := x.tr.Steps[0]; got.Step != "00 follow dev1" || got.Result != "joined" {
		t.Errorf("step %+v", got)
	}
	if len(x.tr.Streams) != 0 {
		t.Errorf("a device's frames are recorded: %v", x.tr.Streams)
	}
}

// With no snapshot in time Follow records the timeout instead of waiting on.
func TestFollowRecordsATimeout(t *testing.T) {
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(quiet.Close)
	sys := newFeedSystem(t)
	sys.srv.Close()
	sys.srv = quiet
	x := newExecutor(t, sys)
	if err := x.follow(0, scenario.Follow{Feed: "dev1", Proc: "A", Timeout: 50 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if got := x.tr.Steps[0].Result; got != "timeout" {
		t.Errorf("result %v", got)
	}
}

func follow(t *testing.T, x *executor, names ...string) {
	t.Helper()
	for i, name := range names {
		if err := x.follow(i, scenario.Follow{Feed: name, Proc: "A", Timeout: 10 * time.Second}); err != nil {
			t.Fatal(err)
		}
	}
}

// A poll whose field already holds, with a device a frame behind the list,
// waits for that device's frame and then matches.
func TestPollWaitsForADeviceBehindTheList(t *testing.T) {
	sys := newFeedSystem(t)
	x := newExecutor(t, sys)
	follow(t, x, "dev1")
	sys.setList(`{"activities":{"t1":` + tree(1, "a") + `}}`)
	go sys.send(0, `{"activities":{"t1":`+tree(1, "a")+`}}`)
	err := x.poll(5, scenario.Poll{Name: "list", Proc: "A", Path: "/v1/sessions/activity", Field: "activities.t1.version", Want: 1,
		Timeout: 10 * time.Second, Feeds: []string{"dev1"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := lastResult(t, x); got["matched"] != true || got["behind"] != nil {
		t.Errorf("result %v", got)
	}
}

// While the field has not reached Want, the next frame of a device is what
// wakes the poll; it matches once the list and the device agree.
func TestPollWakesOnAFrameWhileTheFieldIsAway(t *testing.T) {
	sys := newFeedSystem(t)
	x := newExecutor(t, sys)
	follow(t, x, "dev1")
	sys.setList(`{"activities":{"t1":` + tree(1, "a") + `}}`)
	sys.send(0, `{"activities":{"t1":`+tree(1, "a")+`}}`)
	go func() {
		sys.setList(`{"activities":{"t1":` + tree(2, "a", "b") + `}}`)
		sys.send(0, `{"activities":{"t1":`+tree(2, "a", "b")+`}}`)
	}()
	err := x.poll(5, scenario.Poll{Name: "list", Proc: "A", Path: "/v1/sessions/activity", Field: "activities.t1.version", Want: 2,
		Timeout: 10 * time.Second, Feeds: []string{"dev1"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := lastResult(t, x); got["matched"] != true {
		t.Errorf("result %v", got)
	}
}

// A device that never gets the frame is named, and the poll does not match.
func TestPollNamesADeviceThatStaysBehind(t *testing.T) {
	sys := newFeedSystem(t)
	x := newExecutor(t, sys)
	follow(t, x, "dev1", "dev2")
	sys.setList(`{"activities":{"t1":` + tree(1, "a") + `}}`)
	sys.send(0, `{"activities":{"t1":`+tree(1, "a")+`}}`)
	err := x.poll(5, scenario.Poll{Name: "list", Proc: "A", Path: "/v1/sessions/activity", Field: "activities.t1.version", Want: 1,
		Timeout: 300 * time.Millisecond, Feeds: []string{"dev1", "dev2"}})
	if err != nil {
		t.Fatal(err)
	}
	got := lastResult(t, x)
	if want := []any{"dev2"}; got["matched"] != false || !reflect.DeepEqual(got["behind"], want) {
		t.Errorf("result %v, want behind %v", got, want)
	}
}

// A poll with no devices behaves as before.
func TestPollWithoutFeedsIsTheFieldAlone(t *testing.T) {
	sys := newFeedSystem(t)
	x := newExecutor(t, sys)
	sys.setList(`{"activities":{"t1":` + tree(1, "a") + `}}`)
	if err := x.poll(0, scenario.Poll{Name: "list", Proc: "A", Path: "/v1/sessions/activity", Field: "activities.t1.version", Want: 1,
		Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(lastResult(t, x))
	if string(raw) != `{"matched":true}` {
		t.Errorf("result %s", raw)
	}
}

// A feed name nobody followed is a script error, not a quiet mismatch.
func TestPollRejectsAnUnknownFeed(t *testing.T) {
	x := newExecutor(t, newFeedSystem(t))
	err := x.poll(0, scenario.Poll{Name: "list", Proc: "A", Path: "/v1/sessions/activity", Field: "activities", Absent: true,
		Timeout: time.Second, Feeds: []string{"nobody"}})
	if err == nil || !strings.Contains(err.Error(), `"nobody"`) {
		t.Errorf("error %v", err)
	}
}
