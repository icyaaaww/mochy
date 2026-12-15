//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// heldUpstream streams the first piece of a reply and then holds the
// request open; stopped closes when the request is cancelled.
func heldUpstream(t *testing.T) (url string, reached, stopped chan struct{}) {
	reached, stopped = make(chan struct{}), make(chan struct{})
	var started atomic.Bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if started.Swap(true) {
			t.Error("the model request was retried")
			http.Error(w, "unexpected retry", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":%q,"+
			"\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"par\"}}]}\n\n", upstreamModel)
		w.(http.Flusher).Flush()
		close(reached)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(up.Close)
	return up.URL, reached, stopped
}

// §3.7 "the hint reaches the holder after it changed process": a model
// request sent from the computer is streaming to A when the computer moves
// to B, and A keeps running. Stopping the run on A cancels the request:
// the cancel is hinted on the machine's topic, and B, which holds the
// computer now, sends it, so the upstream request ends. Addressed to the
// process that dispatched it, as before, the hint went to A, which no
// longer held the computer, B never sent the cancel, and the request
// stayed open.
func TestHintReachesTheComputerAfterItMovedProcess(t *testing.T) {
	t.Parallel()
	if !supported() {
		t.Skip("the mochy client runs on darwin and linux only")
	}
	dsn, dir := pgEngine.dsn(t), t.TempDir()
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"), machinesConfig(t, 120)...)
	pc := pairComputer(t, a)
	pc.start()
	eventually(t, "the computer online on A", func() bool { return a.online(pc.id) })
	url, reached, stopped := heldUpstream(t)
	agent := computerAgent(a, url, pc.id)

	// Only A runs when the turn starts, so A's attempt makes the request.
	body := message(agent, "hi")
	var adm admission
	a.call(http.MethodPost, "/api/trees", body, http.StatusAccepted, &adm)
	stream := a.follow(adm, "")
	es := stream.until(t, func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" })
	select {
	case <-reached:
	case <-time.After(runTimeout):
		t.Fatal("the upstream did not flush the first piece")
	}

	b := startServer(t, "B", dsn, filepath.Join(dir, "b"), machinesConfig(t, 120)...)
	pc.proxy.online(b.addr())
	pc.proxy.cut()
	eventually(t, "B holding the computer", func() bool { return b.holds(pc.id) })
	select {
	case <-stopped:
		t.Fatal("the request ended when the computer moved")
	default:
	}

	a.call(http.MethodPost, "/api/runs/stop", map[string]any{"key": body["key"]}, http.StatusNoContent, nil)
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("the stop on A never reached the computer, now held by B: the request is still open")
	}
	es = append(es, stream.toEnd(t)...)
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "par" {
		t.Fatalf("stopped stream = %q, end %s", text(es), end.Raw)
	}
	if row := a.activity()[adm.Branch]; !row.idleWith("cancelled") || row.LatestRun.ID != body["key"] {
		t.Fatalf("activity on A after stop: %+v, latest %+v", row, row.LatestRun)
	}
	h := b.checkReply(adm.Branch, "par", "stopped")
	if got := h[len(h)-1].Body.Origin.Run; got != adm.Run {
		t.Fatalf("stopped reply from %s, want %s", got, adm.Run)
	}
}
