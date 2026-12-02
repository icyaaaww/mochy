package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// Limits of a result the model gets (5c7889d output_storage.go:24-26).
const (
	ResultLimit  = 30_000   // the longest result text the model gets whole
	PersistLimit = 16 << 20 // the most of a result saved to its file
	PreviewBytes = 2_000    // how much of a saved result the model sees
)

// SpillNote ends the description of a tool whose long results are saved
// (5c7889d output_storage.go:43).
const SpillNote = "\n\nOutputs over 30,000 bytes return a partial preview and, when a sandbox is available, a saved file path. " +
	"Use Read with offset/limit or Grep on that path to inspect omitted content. A saved result can still be incomplete when marked partial."

// Reasons a long result was not saved.
const (
	UnsavedNoWorld = "sandbox unavailable; enable a sandbox and Read/Grep tools to retrieve large results"
	UnsavedFailed  = "could not write result file"
)

// Shaped is a long result fitted for the model: Saved is the part of the
// full text written to Spill.Path, Output what the user's card shows of
// it.
type Shaped struct {
	Text   string
	Saved  string
	Spill  *tool.SpillRef
	Output Output
}

// OutputKey is the display key of Output (old _display.tool_output).
const OutputKey = "tool_output"

// Output is how a long result shows on its card, apart from the text the
// model gets (910e189 toolmeta.ToolOutputMeta): where it was saved, how
// much, whether the file holds all of it, and the preview the card renders
// as the result. A result that was not saved has Error and no Path.
type Output struct {
	Path          string `json:"path,omitempty"`
	EnvironmentID string `json:"environment_id,omitempty"`
	OriginalBytes int    `json:"original_bytes"`
	SavedBytes    int    `json:"saved_bytes"`
	Complete      bool   `json:"complete"`
	Preview       string `json:"preview"`
	Error         string `json:"error,omitempty"`
}

// UnsavedOutput is the card of a result of tool name over ResultLimit that
// could not be saved, for reason.
func UnsavedOutput(name tool.ToolName, text, reason string) Output {
	return Output{OriginalBytes: len(text), Preview: previewBody(name, text), Error: reason}
}

// SpillPath is where the full result of exec goes in its World: under
// /tmp/tool-results, as 910e189 saveToolResult (internal/tools/
// output_storage.go:180-201), outside the user's working directory. It
// depends on exec alone, so a rerun overwrites the same file.
func SpillPath(exec kernel.ExecID) string {
	return spillDir + string(exec) + ".txt"
}

const spillDir = "/tmp/tool-results/"

// ShapeText is a result of tool name over ResultLimit saved to
// SpillPath(exec): the model gets a preview and the old <persisted-output>
// block (5c7889d output_storage.go:146-178). The saved result is partial
// when the storage cut it or a tool already did (910e189
// output_storage.go:170). A search result is saved with its Links JSON
// indented, so its saved bytes may exceed the bytes received.
func ShapeText(name tool.ToolName, text string, exec kernel.ExecID) Shaped {
	full := text
	if name == ToolWebSearch {
		full = searchSaved(text)
	}
	saved := Preview(full, PersistLimit)
	path := SpillPath(exec)
	complete := len(saved) == len(full) && !upstreamCut(text)
	status := "Complete tool result saved"
	if !complete {
		status = "Partial tool result saved (storage limit or upstream truncation); omitted content is not in this file"
	}
	msg := fmt.Sprintf("%s\n\n<persisted-output>\n%s: %s\nBytes received by this tool: %d; saved file bytes: %d.\n"+
		"Received bytes are measured after any upstream limits; the source's total output size may be larger. Saved bytes include any JSON formatting.\n"+
		"Use Read with file_path and offset/limit (start with limit=20), or Grep with path to inspect.\n</persisted-output>",
		previewBlock(name, text), status, path, len(text), len(saved))
	return Shaped{Text: msg, Saved: saved, Spill: &tool.SpillRef{Path: path, Bytes: int64(len(saved))},
		Output: Output{Path: path, OriginalBytes: len(text), SavedBytes: len(saved), Complete: complete, Preview: previewBody(name, text)}}
}

// Marks a tool writes into a result it cut. Glob's and Grep's are in
// GlobText and GrepTruncatedNote.
const (
	PageCutMark       = "\n[the page was cut at its size limit]"
	globTruncatedMark = "\n(Results are truncated."
)

func upstreamCut(text string) bool {
	return strings.Contains(text, PageCutMark) ||
		strings.Contains(text, globTruncatedMark) || strings.Contains(text, GrepTruncatedNote)
}

// UnsavedText is a result of tool name over ResultLimit that could not be
// saved.
func UnsavedText(name tool.ToolName, text, reason string) string {
	return previewBlock(name, text) + "\n\n[Output exceeds the inline limit. Not saved: " + reason +
		". Remaining content is unavailable; retry with a narrower request.]"
}

// previewBlock is the head of text and, for output whose end matters (the
// exit status and stderr of a command), its tail, each cut at a line when
// one is near. A search result previews whole hits instead.
func previewBlock(name tool.ToolName, text string) string {
	return "[Partial preview only; content and result entries may be omitted.]\n" + previewBody(name, text)
}

// previewBody is previewBlock without its lead line: what the card parses
// as the result.
func previewBody(name tool.ToolName, text string) string {
	if name == "ReadSession" {
		var page struct {
			Session struct {
				ID         string
				Status     string
				Run        string `json:"run_id"`
				Pending    int    `json:"pending_input_count"`
				Background bool   `json:"background_work_pending"`
			}
			Page  json.RawMessage
			Turns []struct {
				ID, Status string
				Items      []json.RawMessage
			}
		}
		if json.Unmarshal([]byte(text), &page) == nil && len(page.Turns) > 0 {
			t := page.Turns[0]
			headline := fmt.Sprintf("Session: %s (%s), run=%s, pending=%d, background=%t\nPage: %s\nLatest turn: %s (%s)\n", page.Session.ID, page.Session.Status, page.Session.Run, page.Session.Pending, page.Session.Background, page.Page, t.ID, t.Status)
			if n := len(t.Items); n > 0 {
				headline += "Latest item: " + suffix(string(t.Items[n-1]), PreviewBytes/2)
			}
			return headline
		}
	}
	if name == ToolWebSearch {
		return searchPreview(text)
	}
	half := PreviewBytes / 2
	head := Preview(text, half)
	if end := strings.LastIndexByte(head, '\n'); end >= half/2 {
		head = head[:end]
	}
	tail := suffix(text, half)
	if start := strings.IndexByte(tail, '\n'); start >= 0 && start < half/2 {
		tail = tail[start+1:]
	}
	return head +
		fmt.Sprintf("\n…%d bytes omitted…\n", len(text)-len(head)-len(tail)) + tail
}

// Preview returns at most n bytes of text, cut on a UTF-8 boundary.
func Preview(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// suffix returns at most the last n bytes of text, cut on a UTF-8 boundary.
func suffix(text string, n int) string {
	if len(text) <= n {
		return text
	}
	at := len(text) - n
	for at < len(text) && !utf8.RuneStart(text[at]) {
		at++
	}
	return text[at:]
}
