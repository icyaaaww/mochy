package einochat

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// Image models (Nano Banana 2.1) send interim "thought" images before the
// final one. eino-ext's response conversion drops the thought flag on image
// parts, so drafts would reach the reply as extra copies of the answer; they
// are removed from a whole (200, JSON) response before it is converted (old
// gemini_thought_images.go, code:model#56). Streamed responses pass as
// they are.
type thoughtImageFilter struct{ base http.RoundTripper }

func (f thoughtImageFilter) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := f.base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if filtered, ok := dropThoughtImages(body); ok {
		body = filtered
		resp.Header.Del("Content-Length")
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}

// dropThoughtImages returns body without image parts marked thought, and
// false when there were none.
func dropThoughtImages(body []byte) ([]byte, bool) {
	if !bytes.Contains(body, []byte(`"thought"`)) || !bytes.Contains(body, []byte(`"inlineData"`)) {
		return nil, false
	}
	var resp map[string]json.RawMessage
	var candidates []map[string]json.RawMessage
	if json.Unmarshal(body, &resp) != nil || json.Unmarshal(resp["candidates"], &candidates) != nil {
		return nil, false
	}
	dropped := false
	for _, c := range candidates {
		dropped = dropCandidateThoughtImages(c) || dropped
	}
	if !dropped {
		return nil, false
	}
	resp["candidates"], _ = json.Marshal(candidates)
	out, err := json.Marshal(resp)
	return out, err == nil
}

func dropCandidateThoughtImages(candidate map[string]json.RawMessage) bool {
	var content map[string]json.RawMessage
	var parts []json.RawMessage
	if json.Unmarshal(candidate["content"], &content) != nil || json.Unmarshal(content["parts"], &parts) != nil {
		return false
	}
	kept := parts[:0]
	for _, p := range parts {
		var part struct {
			Thought    bool            `json:"thought"`
			InlineData json.RawMessage `json:"inlineData"`
		}
		if json.Unmarshal(p, &part) == nil && part.Thought && part.InlineData != nil {
			continue
		}
		kept = append(kept, p)
	}
	if len(kept) == len(parts) {
		return false
	}
	content["parts"], _ = json.Marshal(kept)
	candidate["content"], _ = json.Marshal(content)
	return true
}
