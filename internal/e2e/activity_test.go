//go:build e2e

package e2e

import (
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
