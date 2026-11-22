//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func failureCount(t *testing.T, db store.DB, channelKey string) int {
	t.Helper()
	var n int
	if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		if channelKey == "" {
			return query.Of(tx).QueryRow(`SELECT COUNT(*) FROM model_channel_failures`).Scan(&n)
		}
		return query.Of(tx).QueryRow(`SELECT COUNT(*) FROM model_channel_failures WHERE channel = ?`, channelKey).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// End-to-end verification of slow-TTFT manual notice (with first-token
// recovery) and slow-TTFT automatic channel switch (without blaming the slow
// channel).
func TestSlowTTFTNoticeAndAutoSwitch(t *testing.T) {
	dsn := pgEngine.dsn(t)
	first, second := fakeoai.New(t), fakeoai.New(t)
	s := startServer(t, "server", dsn, filepath.Join(t.TempDir(), "state"))
	preset, firstKey, secondKey := s.configureTwo(first, second)

	db, err := pg.Open(t.Context(), dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Manual mode (slow_ttft_auto: false): emit slow_ttft notice after 5s, keep
	// waiting, and complete on the first channel once its first token arrives.
	s.call(http.MethodPut, "/api/v1/routing-policy", map[string]any{
		"sticky_ttl_sec":          0,
		"slow_ttft_sec":           5,
		"slow_ttft_auto":          false,
		"first_frame_timeout_sec": 20,
	}, http.StatusOK, nil)

	gate1 := fakeoai.NewGate()
	t.Cleanup(gate1.Release)
	first.Enqueue(fakeoai.Reply{Content: []string{"from first"}, Hold: gate1, HoldBefore: 0})
	adm := s.newTree(preset, "slow manual")
	st := s.follow(adm.Exec, "")

	var retryVal struct {
		Reason     string `json:"reason"`
		Channel    string `json:"channel"`
		ProviderID string `json:"provider_id"`
		Switchable bool   `json:"switchable"`
		DelayMs    int64  `json:"delay_ms"`
	}
	before := st.until(t, func(e event) bool {
		if e.Type != "CUSTOM" || e.Name != "run_retry" {
			return false
		}
		if err := json.Unmarshal(e.Value, &retryVal); err != nil {
			t.Fatalf("run_retry %s: %v", e.Value, err)
		}
		return retryVal.Reason == "slow_ttft"
	})
	if retryVal.Channel != "first" || retryVal.ProviderID != firstKey || !retryVal.Switchable || retryVal.DelayMs != 5000 {
		t.Fatalf("slow_ttft retry = %+v", retryVal)
	}
	gate1.Release()
	es := append(before, st.toEndBy(t, time.Now().Add(30*time.Second))...)
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "from first" {
		t.Fatalf("manual slow run ended with %s, text %q", end.Raw, text(es))
	}
	for _, e := range es {
		if e.Type == "CUSTOM" && e.Name == "provider_fallback" {
			t.Fatalf("unexpected fallback during manual recovery: %s", e.Raw)
		}
	}
	if chatCalls(first) != 1 || chatCalls(second) != 0 || failureCount(t, db, "") != 0 {
		t.Fatalf("calls=%d/%d failures=%d", chatCalls(first), chatCalls(second), failureCount(t, db, ""))
	}

	// Auto mode (slow_ttft_auto: true): switch to second after 5s with reason
	// slow_ttft, no retries, and no channel health blame.
	s.call(http.MethodPut, "/api/v1/routing-policy", map[string]any{
		"sticky_ttl_sec":          0,
		"slow_ttft_sec":           5,
		"slow_ttft_auto":          true,
		"first_frame_timeout_sec": 20,
	}, http.StatusOK, nil)

	gate2 := fakeoai.NewGate()
	t.Cleanup(gate2.Release)
	first.Enqueue(fakeoai.Reply{Content: []string{"too slow"}, Hold: gate2, HoldBefore: 0})
	second.Enqueue(fakeoai.Text("from second"))
	adm2 := s.send(adm.Branch, preset, "slow auto")
	es2 := s.follow(adm2.Exec, "").toEndBy(t, time.Now().Add(30*time.Second))
	if end := es2[len(es2)-1]; end.Type != "RUN_FINISHED" || text(es2) != "from second" {
		t.Fatalf("auto slow run ended with %s, text %q", end.Raw, text(es2))
	}
	var fbCount, retryCount int
	var fb struct {
		FromID string `json:"from_provider_id"`
		ToID   string `json:"to_provider_id"`
		Reason string `json:"reason"`
	}
	for _, e := range es2 {
		if e.Type == "CUSTOM" && e.Name == "run_retry" {
			retryCount++
		}
		if e.Type == "CUSTOM" && e.Name == "provider_fallback" {
			fbCount++
			if err := json.Unmarshal(e.Value, &fb); err != nil {
				t.Fatalf("provider_fallback %s: %v", e.Value, err)
			}
		}
	}
	if retryCount != 0 || fbCount != 1 || fb.FromID != firstKey || fb.ToID != secondKey || fb.Reason != "slow_ttft" {
		t.Fatalf("retries=%d fbCount=%d fb=%+v", retryCount, fbCount, fb)
	}
	if chatCalls(first) != 2 || chatCalls(second) != 1 || failureCount(t, db, "") != 0 {
		t.Fatalf("calls=%d/%d failures=%d", chatCalls(first), chatCalls(second), failureCount(t, db, ""))
	}
}

// End-to-end verification of the first-frame timeout redline: after emitting a
// slow-TTFT notice at 5s, hitting the 10s redline aborts without retrying,
// blames the channel in model_channel_failures, and switches with reason
// first_frame_timeout.
func TestFirstFrameTimeoutRedline(t *testing.T) {
	dsn := pgEngine.dsn(t)
	first, second := fakeoai.New(t), fakeoai.New(t)
	s := startServer(t, "server", dsn, filepath.Join(t.TempDir(), "state"))
	preset, firstKey, secondKey := s.configureTwo(first, second)

	db, err := pg.Open(t.Context(), dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	s.call(http.MethodPut, "/api/v1/routing-policy", map[string]any{
		"sticky_ttl_sec":          0,
		"slow_ttft_sec":           5,
		"slow_ttft_auto":          false,
		"first_frame_timeout_sec": 10,
	}, http.StatusOK, nil)

	gate := fakeoai.NewGate()
	t.Cleanup(gate.Release)
	first.Enqueue(fakeoai.Reply{Content: []string{"hung"}, Hold: gate, HoldBefore: 0})
	second.Enqueue(fakeoai.Text("rescued"))
	adm := s.newTree(preset, "redline")
	es := s.follow(adm.Exec, "").toEndBy(t, time.Now().Add(30*time.Second))
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "rescued" {
		t.Fatalf("redline run ended with %s, text %q", end.Raw, text(es))
	}
	var gotSlowRetry bool
	var fb struct {
		FromID string `json:"from_provider_id"`
		ToID   string `json:"to_provider_id"`
		Reason string `json:"reason"`
	}
	fbCount := 0
	for _, e := range es {
		if e.Type == "CUSTOM" && e.Name == "run_retry" {
			var r struct {
				Reason  string `json:"reason"`
				DelayMs int64  `json:"delay_ms"`
			}
			if err := json.Unmarshal(e.Value, &r); err != nil {
				t.Fatalf("run_retry %s: %v", e.Value, err)
			}
			if r.Reason == "slow_ttft" && r.DelayMs == 5000 {
				gotSlowRetry = true
			}
		}
		if e.Type == "CUSTOM" && e.Name == "provider_fallback" {
			fbCount++
			if err := json.Unmarshal(e.Value, &fb); err != nil {
				t.Fatalf("provider_fallback %s: %v", e.Value, err)
			}
		}
	}
	if !gotSlowRetry || fbCount != 1 || fb.FromID != firstKey || fb.ToID != secondKey || fb.Reason != "first_frame_timeout" {
		t.Fatalf("gotSlowRetry=%v fbCount=%d fb=%+v", gotSlowRetry, fbCount, fb)
	}
	if chatCalls(first) != 1 || chatCalls(second) != 1 {
		t.Fatalf("calls=%d/%d, want 1/1 (no retries after redline)", chatCalls(first), chatCalls(second))
	}
	if n := failureCount(t, db, firstKey+"|"+upstreamModel); n != 1 {
		t.Fatalf("model_channel_failures for first = %d, want 1", n)
	}
}
