package migrate

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"

	"github.com/mochyai/difftest/fakeup"
)

// reads are what the reader phase asks both systems, the same requests in
// the same order: each user's list, every session's history, tree and
// leaf, the configuration, the usage summary, then a continue of the cut
// reply, a send on the user's own channel and on the deployment channel,
// and the lists again.
type reads struct {
	users []string
	admin string
	w     *written
	// sends are the sessions a new message goes to after the reads, with
	// the lane its answer comes from.
	sends [][2]string
	// cont is the session the continue runs on.
	cont string
}

func (r reads) run(ctx context.Context, c *client) error {
	names := make([]string, 0, len(r.w.sessions))
	for n := range r.w.sessions {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, u := range r.users {
		if _, err := c.must(ctx, "list "+u, u, http.MethodGet, "/v1/sessions/activity", nil); err != nil {
			return err
		}
		for _, p := range []string{"/v1/providers", "/v1/providers/official", "/v1/models", "/v1/agents", "/v1/preferences"} {
			if _, err := c.must(ctx, p+" "+u, u, http.MethodGet, p, nil); err != nil {
				return err
			}
		}
	}
	for _, n := range names {
		u, s := r.w.owner[n], r.w.sessions[n]
		for _, p := range []string{"", "/tree", "/leaf"} {
			if _, err := c.must(ctx, n+p, u, http.MethodGet, "/v1/sessions/"+s+p, nil); err != nil {
				return err
			}
		}
	}
	if r.admin != "" {
		if _, err := c.must(ctx, "usage", r.admin, http.MethodGet, "/v1/usage/summary", nil); err != nil {
			return err
		}
	}
	if r.cont != "" {
		body := map[string]any{"runId": "run-continue", "continue": true, "sessionId": r.w.sessions[r.cont], "messages": []any{},
			"forwardedProps": map[string]any{"model": "difftest-model", "mode": "chat"}}
		if _, _, err := c.chat(ctx, "continue", r.w.owner[r.cont], body); err != nil {
			return err
		}
	}
	for i, s := range r.sends {
		name, lane := s[0], s[1]
		body := chatBody(fmt.Sprintf("run-send-%d", i), "One more "+fakeup.Marker(lane))
		body["sessionId"] = r.w.sessions[name]
		if name == "own" {
			body["forwardedProps"] = map[string]any{"model": "alice-model", "mode": "chat"}
		}
		if _, _, err := c.chat(ctx, "send "+name, r.w.owner[name], body); err != nil {
			return err
		}
	}
	for _, u := range r.users {
		if _, err := c.must(ctx, "list after "+u, u, http.MethodGet, "/v1/sessions/activity", nil); err != nil {
			return err
		}
	}
	for _, n := range names {
		if !slices.ContainsFunc(r.sends, func(s [2]string) bool { return s[0] == n }) && n != r.cont {
			continue
		}
		if _, err := c.must(ctx, n+" after", r.w.owner[n], http.MethodGet, "/v1/sessions/"+r.w.sessions[n], nil); err != nil {
			return err
		}
	}
	return nil
}

// readReplies are the answers to the reader phase's model calls.
func readReplies(up *fakeup.Server, r reads) {
	if r.cont != "" {
		up.Push(r.cont, fakeup.Reply{Text: "the rest"})
	}
	for _, s := range r.sends {
		up.Push(s[1], fakeup.Reply{Text: "one more answer"})
	}
}
