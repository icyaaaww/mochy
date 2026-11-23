package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestItemViewFields(t *testing.T) {
	created := time.Date(2026, 10, 29, 8, 30, 0, 0, time.UTC)
	updated := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	stopAt := time.Date(2026, 10, 30, 11, 59, 0, 0, time.UTC)
	stop := &wire.RunStop{Kind: "rate_limited", Channel: "primary", ProviderID: "p1", Error: "429", At: stopAt}

	it := domain.ListItem{
		Entry: domain.Entry{
			Tree:           "t1",
			Branch:         "b1",
			Origin:         domain.OriginUser,
			Title:          "Deploy",
			CreatedAt:      created,
			LastActivityAt: updated,
			ActiveRunID:    "r2",
			LastEndedSeq:   1,
		},
		Unread: true,
		Responders: []domain.Responder{
			{Mode: "chat", Model: "m1", Upstream: "model-alpha", Agent: "a1"},
			{Mode: "agent", Model: "m2"},
		},
		ActiveRun: &domain.RunView{Run: "r2", ClientRun: "c2", Status: domain.RunRunning},
		LatestRun: &domain.RunView{Run: "r1", ClientRun: "c1", Status: domain.RunFailed, FinalNo: 7, Stop: stop},
		UnreadRuns: []domain.RunView{
			{Run: "r1", ClientRun: "c1", Status: domain.RunFailed, FinalNo: 7, Stop: stop},
		},
	}

	raw, err := json.Marshal(ItemView(it))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["created_at"] != "2026-10-29T08:30:00Z" {
		t.Fatalf("created_at = %v", got["created_at"])
	}
	if got["updated_at"] != "2026-10-30T12:00:00Z" {
		t.Fatalf("updated_at = %v", got["updated_at"])
	}
	if _, hasOrigin := got["origin"]; hasOrigin {
		t.Fatalf("user branch without spawn should omit origin: %s", raw)
	}

	responders := got["responders"].([]any)
	r0 := responders[0].(map[string]any)
	if r0["upstream"] != "model-alpha" || r0["model"] != "m1" || r0["agent_id"] != "a1" {
		t.Fatalf("responder[0] = %v", r0)
	}
	r1 := responders[1].(map[string]any)
	if _, hasUpstream := r1["upstream"]; hasUpstream {
		t.Fatalf("responder[1] should omit empty upstream: %v", r1)
	}

	active := got["active_run"].(map[string]any)
	if active["run_id"] != "c2" || active["final_message_id"] != float64(0) {
		t.Fatalf("active_run = %v", active)
	}
	if _, hasStop := active["stop"]; hasStop {
		t.Fatalf("active_run should omit nil stop: %v", active)
	}
	if strings.Contains(string(raw), `"exec_id"`) {
		t.Fatalf("run JSON must not carry exec_id: %s", raw)
	}

	latest := got["latest_run"].(map[string]any)
	if latest["final_message_id"] != float64(7) {
		t.Fatalf("latest_run final_message_id = %v", latest["final_message_id"])
	}
	gotStop := latest["stop"].(map[string]any)
	if gotStop["kind"] != "rate_limited" || gotStop["channel"] != "primary" || gotStop["provider_id"] != "p1" {
		t.Fatalf("latest_run stop = %v", gotStop)
	}

	unread := got["unread_runs"].([]any)[0].(map[string]any)
	if unread["final_message_id"] != float64(7) || unread["stop"] == nil {
		t.Fatalf("unread_runs[0] = %v", unread)
	}
}

func TestItemViewDelegationOriginWithoutSpawn(t *testing.T) {
	bare := domain.ListItem{
		Entry: domain.Entry{
			Tree:   "t1",
			Branch: "sub1",
			Origin: domain.OriginDelegation,
		},
	}
	raw, err := json.Marshal(ItemView(bare))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Origin *OriginJSON `json:"origin"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Origin == nil || got.Origin.Kind != string(domain.OriginDelegation) {
		t.Fatalf("origin = %+v, raw = %s", got.Origin, raw)
	}

	withSpawn := domain.ListItem{
		Entry: domain.Entry{
			Tree:   "t1",
			Branch: "sub2",
			Origin: domain.OriginDelegation,
			Spawn: &domain.Spawn{
				ParentTree:   "t1",
				ParentBranch: "main",
				RootTree:     "t1",
				Depth:        1,
				ToolCall:     "call_1",
				AgentID:      "explorer",
				AgentName:    "Explorer",
				Task:         "Inspect routes",
			},
		},
	}
	v := ItemView(withSpawn)
	if v.Origin == nil || v.Origin.Kind != string(domain.OriginDelegation) ||
		v.Origin.ParentBranch != "main" || v.Origin.Task != "Inspect routes" {
		t.Fatalf("spawn origin = %+v", v.Origin)
	}
}
