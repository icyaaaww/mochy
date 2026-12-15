//go:build e2e

package e2e

import (
	"cmp"
	"net/http"
	"testing"
)

// listed is one branch of GET /activity/list.
type listed struct {
	Branch      string `json:"branch_id"`
	Tree        string `json:"tree_id"`
	Title       string `json:"title"`
	LastMessage string `json:"last_message"`
	Status      string `json:"status"`
	Running     bool   `json:"running"`
	HasUnread   bool   `json:"has_unread"`
	ActiveRun   *struct {
		ID     string `json:"run_id"`
		Status string `json:"status"`
	} `json:"active_run"`
	LatestRun *struct {
		ID     string `json:"run_id"`
		Status string `json:"status"`
	} `json:"latest_run"`
}

// activity is the owner's whole list, by branch.
func (c *client) activity() map[string]listed {
	c.t.Helper()
	var out struct {
		Trees map[string]struct {
			Branches []listed `json:"branches"`
		} `json:"trees"`
	}
	c.call(http.MethodGet, "/api/activity/list", nil, http.StatusOK, &out)
	m := map[string]listed{}
	for _, t := range out.Trees {
		for _, b := range t.Branches {
			m[b.Branch] = b
		}
	}
	return m
}

// latest is the status of branch's latest run in the list, "" for none.
func (c *client) latest(t *testing.T, branch string) string {
	t.Helper()
	b, ok := c.activity()[branch]
	if !ok {
		t.Fatalf("branch %s is not in the activity list", branch)
	}
	if b.LatestRun == nil {
		return ""
	}
	return b.LatestRun.Status
}

func (b listed) idleWith(status string) bool {
	return b.Branch != "" && b.Status == "idle" && !b.Running && b.ActiveRun == nil &&
		b.LatestRun != nil && b.LatestRun.ID != "" && b.LatestRun.Status == status
}

// checkReply reads the committed message independently of the stream. History
// names the producing run, while the list shows its admit key when it has one.
func (c *client) checkReply(branch, want, outcome string) []entry {
	c.t.Helper()
	h := c.history(branch)
	if len(h) == 0 {
		c.t.Fatalf("empty history on %s, want %q", branch, want)
	}
	last := h[len(h)-1]
	id := last.Body.Origin.Run
	if last.Kind != "node" || last.Body.Role != "assistant" || id == "" || last.Body.Superseded ||
		last.Body.Incomplete != (outcome == "stopped") || last.text() != want {
		c.t.Fatalf("last message on %s = %s, want %s reply %q", branch, last.Raw, outcome, want)
	}
	var run struct {
		ID, Branch, Status string
		AdmitKey           string `json:"admit_key"`
		Outcome            struct{ Kind string }
	}
	c.call(http.MethodGet, "/api/runs/"+id, nil, http.StatusOK, &run)
	if run.ID != id || run.Branch != branch || run.Status != "ended" || run.Outcome.Kind != outcome {
		c.t.Fatalf("run %s on %s = %+v, want ended/%s", id, branch, run, outcome)
	}
	status := "succeeded"
	if outcome == "stopped" {
		status = "cancelled"
	}
	if b := c.activity()[branch]; !b.idleWith(status) || b.LatestRun.ID != cmp.Or(run.AdmitKey, id) {
		c.t.Fatalf("activity on %s = %+v, latest %+v, want idle after %+v", branch, b, b.LatestRun, run)
	}
	return h
}
