package migrate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/difftest/scenario"
)

// client is one system's /api for the test's users, recording every
// response in a transcript the way drive does.
type client struct {
	base   string
	tokens map[string]string // user -> bearer
	tr     scenario.Transcript
}

func newClient(base string, tokens map[string]string) *client {
	return &client{base: base, tokens: tokens, tr: scenario.Transcript{Streams: map[string][]scenario.SSEFrame{}}}
}

func (c *client) request(ctx context.Context, user, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if t := c.tokens[user]; t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	return http.DefaultClient.Do(req)
}

// call sends a request and records its response as step name; the decoded
// body is returned.
func (c *client) call(ctx context.Context, name, user, method, path string, body any) (int, any, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.request(ctx, user, method, path, body)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", name, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	var v any
	if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &v) != nil {
		v = string(raw)
	}
	c.tr.HTTP = append(c.tr.HTTP, scenario.HTTPFrame{Step: name, Method: method, Path: path, Status: resp.StatusCode, Body: v})
	return resp.StatusCode, v, nil
}

// must is call failing on a status outside ok (default 200).
func (c *client) must(ctx context.Context, name, user, method, path string, body any, ok ...int) (any, error) {
	if len(ok) == 0 {
		ok = []int{http.StatusOK}
	}
	code, v, err := c.call(ctx, name, user, method, path, body)
	if err != nil {
		return nil, err
	}
	for _, s := range ok {
		if code == s {
			return v, nil
		}
	}
	return nil, fmt.Errorf("%s: %s %s = %d %v", name, method, path, code, v)
}

// chat posts a chat body and records the stream until the run ends; it
// returns the threadId and sessionId of RUN_STARTED. A run ending in
// RUN_ERROR is an error unless the body's runId ends in "-cut", a run cut
// by the length limit on purpose.
func (c *client) chat(ctx context.Context, name, user string, body map[string]any) (thread, session string, err error) {
	cut := strings.HasSuffix(fmt.Sprint(body["runId"]), "-cut")
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := c.request(ctx, user, http.MethodPost, "/v1/chat", body)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return "", "", fmt.Errorf("%s: chat = %d %s", name, resp.StatusCode, raw)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	var frames []scenario.SSEFrame
	offset := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			offset = ""
		case strings.HasPrefix(line, "id:"):
			offset = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "data:"):
			var ev map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev) != nil {
				continue
			}
			frames = append(frames, scenario.SSEFrame{Offset: offset, Event: ev})
			switch ev["type"] {
			case "RUN_STARTED":
				thread, _ = ev["threadId"].(string)
				session, _ = ev["sessionId"].(string)
			case "RUN_FINISHED", "RUN_ERROR":
				c.tr.Streams[name] = frames
				if ev["type"] == "RUN_ERROR" && !cut {
					err = fmt.Errorf("%s: %v", name, ev["message"])
				}
				return thread, session, err
			}
		}
	}
	c.tr.Streams[name] = frames
	return thread, session, fmt.Errorf("%s: stream ended without the run's end (%v)", name, sc.Err())
}

// at reads the dotted path (keys and list indexes) of v.
func at(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func atInt(v any, path string) int64 {
	f, _ := at(v, path).(float64)
	return int64(f)
}

// messageID is the id of the message at index i of a history response.
func messageID(v any, i int) int64 { return atInt(v, "messages."+strconv.Itoa(i)+".id") }

func userText(text string) map[string]any {
	return map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}
}

// chatBody is a chat-mode body on the deployment channel's model.
func chatBody(run, text string) map[string]any {
	return map[string]any{"runId": run, "messages": []any{userText(text)},
		"forwardedProps": map[string]any{"model": scenario.Model, "mode": "chat"}}
}

// newLogin signs sub, named name, in to the new server at base (its /api root) through
// its login routes and p, as a browser does; it returns the session token
// the old frontend's cookie would carry.
func newLogin(ctx context.Context, p *idp, base, sub, name string) (string, error) {
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(target string, cookies []*http.Cookie) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := hc.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return resp, err
	}
	l, err := get(base+"/auth/login", nil)
	if err != nil {
		return "", err
	}
	q, err := p.approve(l.Header.Get("Location"), sub, name)
	if err != nil {
		return "", err
	}
	cb, err := get(base+"/auth/callback?"+q.Encode(), l.Cookies())
	if err != nil {
		return "", err
	}
	for _, c := range cb.Cookies() {
		if c.Name == "mochy_session" && c.Value != "" {
			return c.Value, nil
		}
	}
	return "", fmt.Errorf("migrate: new-server login of %s = %d, no session cookie", sub, cb.StatusCode)
}
