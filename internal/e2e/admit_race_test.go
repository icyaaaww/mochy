//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

// racers is how many clients post the same request at once.
const racers = 6

// reply is one admission response.
type reply struct {
	admission
	Item     string `json:"item"`
	Replayed bool   `json:"replayed"`
}

// race posts body to path from racers goroutines released together; every
// response must be 202.
func (c *client) race(path string, body any) []reply {
	c.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	reqs := make([]*http.Request, racers)
	for i := range reqs {
		reqs[i] = c.request(http.MethodPost, path, nil)
		reqs[i].Body = io.NopCloser(bytes.NewReader(b))
		reqs[i].Header.Set("Content-Type", "application/json")
	}
	type result struct {
		code int
		body []byte
		err  error
	}
	out := make([]result, racers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, req := range reqs {
		wg.Go(func() {
			<-start
			resp, err := c.http.Do(req)
			if err != nil {
				out[i].err = err
				return
			}
			defer resp.Body.Close()
			out[i].code = resp.StatusCode
			out[i].body, out[i].err = io.ReadAll(resp.Body)
		})
	}
	close(start)
	wg.Wait()
	replies := make([]reply, racers)
	for i, r := range out {
		if r.err != nil || r.code != http.StatusAccepted {
			c.t.Fatalf("racer %d: POST %s = %d, %v: %s", i, path, r.code, r.err, r.body)
		}
		if err := json.Unmarshal(r.body, &replies[i]); err != nil {
			c.t.Fatalf("racer %d: decode %s: %v", i, r.body, err)
		}
	}
	return replies
}

// branches is how many branches tree has.
func (c *client) branches(tree string) int {
	c.t.Helper()
	var m struct {
		Branches []json.RawMessage `json:"branches"`
	}
	c.call(http.MethodGet, "/api/trees/"+tree+"/map", nil, http.StatusOK, &m)
	return len(m.Branches)
}
