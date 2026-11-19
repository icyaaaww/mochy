// Package report merges the browser driver's runs into one report: per
// flow pass, fail or flaky, the failing step, and every failed request,
// rejected event, console error and page error with the backend package
// that owns it.
package report

import (
	"encoding/json"
	"fmt"
	"os"
)

// Run is what one driver run writes (driver/run.cjs).
type Run struct {
	Flows []Flow `json:"flows"`
}

// Flow is one flow of one run.
type Flow struct {
	Name       string    `json:"name"`
	Passed     bool      `json:"passed"`
	FailedStep string    `json:"failed_step,omitempty"`
	Error      string    `json:"error,omitempty"`
	Route      string    `json:"route,omitempty"` // "METHOD /path" the failed step exercises
	Steps      []Step    `json:"steps"`
	Requests   []Request `json:"requests"` // non-2xx or failed only
	Console    []Console `json:"console"`  // errors and warnings
	PageErrors []string  `json:"page_errors"`
	Rejected   []Event   `json:"rejected_events"`
}

// Step is one named step and its outcome.
type Step struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	MS   int    `json:"ms"`
}

// Request is a non-2xx response or a request that failed outright.
type Request struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Status  int    `json:"status"`         // 0: failed without a response
	Body    string `json:"body,omitempty"` // excerpt
	Failure string `json:"failure,omitempty"`
	// Expected: the flow asserts this status (a GET after a delete is 404),
	// so it is listed but never blamed.
	Expected bool `json:"expected,omitempty"`
}

// Console is one console message.
type Console struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Event is a stream frame the frontend's guards rejected.
type Event struct {
	Stream string `json:"stream,omitempty"` // URL path; empty is the chat stream
	Type   string `json:"type,omitempty"`
	Sample string `json:"sample"`
}

// ReadRun loads one driver result file.
func ReadRun(path string) (Run, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Run{}, err
	}
	var r Run
	if err := json.Unmarshal(raw, &r); err != nil {
		return Run{}, fmt.Errorf("report: %s: %w", path, err)
	}
	return r, nil
}
