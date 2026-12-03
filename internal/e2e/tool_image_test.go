//go:build e2e

package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// onePixelPNG is a valid 1x1 PNG, small enough that Read keeps its bytes.
const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jUaUAAAAASUVORK5CYII="

// resultFrame is a profile 3 TOOL_CALL_RESULT as e2e reads it.
type resultFrame struct {
	Content  json.RawMessage            `json:"content"`
	Metadata map[string]json.RawMessage `json:"metadata"`
}

// resultsOf are the TOOL_CALL_RESULT events of call in es, and how many
// tool_result_metadata events name it.
func resultsOf(t *testing.T, es []event, call string) (results []event, metadata int) {
	t.Helper()
	for _, e := range es {
		switch {
		case e.Type == "TOOL_CALL_RESULT" && e.ToolCallID == call:
			results = append(results, e)
		case e.Type == "CUSTOM" && e.Name == "tool_result_metadata":
			var v struct {
				Call string `json:"tool_call_id"`
			}
			if err := json.Unmarshal(e.Value, &v); err != nil {
				t.Fatalf("tool_result_metadata %s: %v", e.Raw, err)
			}
			if v.Call == call {
				metadata++
			}
		}
	}
	return results, metadata
}

// frame2 is the part of a profile 2 frame e2e checks.
type frame2 struct {
	Type       string          `json:"type"`
	Name       string          `json:"name"`
	ToolCallID string          `json:"toolCallId"`
	Content    json.RawMessage `json:"content"`
	Value      json.RawMessage `json:"value"`
}

// profile2 is a's whole stream as a client that asks for no profile reads
// it once the run ended.
func profile2(t *testing.T, p *proc, a admission) []frame2 {
	t.Helper()
	code, body := p.do(http.MethodGet, "/api/branches/"+a.Branch+"/events?run="+a.Run, nil)
	if code != http.StatusOK {
		t.Fatalf("profile 2 stream = %d %s", code, body)
	}
	var out []frame2
	for _, block := range strings.Split(string(body), "\n\n") {
		for _, line := range strings.Split(block, "\n") {
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			var f frame2
			if err := json.Unmarshal([]byte(data), &f); err != nil {
				t.Fatalf("profile 2 frame %q: %v", data, err)
			}
			out = append(out, f)
		}
	}
	return out
}

// A Read of an image on the user's computer shows the image with its
// result. A profile 3 stream writes one TOOL_CALL_RESULT for the call: its
// content is the text, then the image as a URL part that serves the
// file's bytes. Profile 2 still writes the result and then its metadata,
// with the image signed there.
func TestReadImageStreamsWithItsResult(t *testing.T) {
	t.Parallel()
	if !supported() {
		t.Skip("the mochy client runs on darwin and linux only")
	}
	s := startServer(t, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"), machinesConfig(t, 120)...)
	pc := pairComputer(t, s)
	pc.start()
	eventually(t, "the computer online", func() bool { return s.online(pc.id) })
	png, err := base64.StdEncoding.DecodeString(onePixelPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pc.path("dot.png"), png, 0o600); err != nil {
		t.Fatal(err)
	}
	up := fakeoai.New(t,
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "use", Name: "use_environment", Arguments: useOnce(pc.id)}}},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "read", Name: "Read", Arguments: jsonArgs(map[string]any{
			"file_path": pc.path("dot.png")})}}},
		fakeoai.Text("a dot"))
	adm := s.newTree(s.configure(up, "fs"), "look at the dot")
	es := s.follow(adm, "").toEndBy(t, time.Now().Add(bootTimeout))
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "a dot" {
		t.Fatalf("run ended with %s after %s, text %q", end.Raw, types(es), text(es))
	}

	results, metadata := resultsOf(t, es, "read")
	if len(results) != 1 || metadata != 0 {
		t.Fatalf("%d results and %d metadata events for the Read, want one result: %s", len(results), metadata, types(es))
	}
	var r resultFrame
	if err := json.Unmarshal([]byte(results[0].Raw), &r); err != nil {
		t.Fatal(err)
	}
	var parts []struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Source struct {
			Type     string `json:"type"`
			Value    string `json:"value"`
			MimeType string `json:"mimeType"`
		} `json:"source"`
	}
	if err := json.Unmarshal(r.Content, &parts); err != nil || len(parts) != 2 || parts[0].Type != "text" || parts[0].Text == "" ||
		parts[1].Type != "image" || parts[1].Source.Type != "url" || parts[1].Source.MimeType != "image/png" {
		t.Fatalf("content %s (%v), want the text then the image", r.Content, err)
	}
	code, got := s.do(http.MethodGet, parts[1].Source.Value, nil)
	if code != http.StatusOK || !bytes.Equal(got, png) {
		t.Fatalf("GET %s = %d, %d bytes; want the file's %d", parts[1].Source.Value, code, len(got), len(png))
	}

	var result, signed bool
	for _, f := range profile2(t, s, adm) {
		switch {
		case f.Type == "TOOL_CALL_RESULT" && f.ToolCallID == "read":
			var content string
			result = json.Unmarshal(f.Content, &content) == nil && content == parts[0].Text
		case f.Type == "CUSTOM" && f.Name == "tool_result_metadata":
			var v struct {
				Call   string `json:"tool_call_id"`
				Images []struct {
					URL string `json:"url"`
				} `json:"images"`
			}
			signed = signed || result && json.Unmarshal(f.Value, &v) == nil && v.Call == "read" && len(v.Images) == 1 &&
				strings.HasPrefix(v.Images[0].URL, "/api/blob/")
		}
	}
	if !result || !signed {
		t.Fatalf("profile 2: result %v, signed metadata after it %v", result, signed)
	}
}
