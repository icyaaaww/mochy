package drive

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/difftest/scenario"
)

func TestLookup(t *testing.T) {
	doc := decodeBody([]byte(`{"tasks":[{"id":"a","tool":"Agent"},{"id":"b","tool":"exec_command","n":7}],"id":42}`))
	tests := []struct {
		path string
		want string
		ok   bool
	}{
		{"id", "42", true},
		{"tasks.1.id", "b", true},
		{"tasks[tool=exec_command].id", "b", true},
		{"tasks[tool=exec_command].n", "7", true},
		{"tasks[tool=none].id", "", false},
		{"tasks.5.id", "", false},
		{"missing", "", false},
	}
	for _, tt := range tests {
		v, ok := lookup(doc, tt.path)
		if ok != tt.ok || ok && text(v) != tt.want {
			t.Errorf("%s: %v %v, want %q %v", tt.path, v, ok, tt.want, tt.ok)
		}
	}
	vs := vars{"session": "s1"}
	if got := vs.expand("/v1/sessions/{{session}}/inbox/{{item}}"); got != "/v1/sessions/s1/inbox/{{item}}" {
		t.Errorf("expand %q", got)
	}
}

func TestScrubReplacesTheRunDir(t *testing.T) {
	tr := scenario.Transcript{HTTP: []scenario.HTTPFrame{{Body: map[string]any{"dir": "/tmp/run-1/computer/work", "n": json.Number("3")}}}}
	out, err := scrub(tr, "/tmp/run-1")
	if err != nil {
		t.Fatal(err)
	}
	body := out.HTTP[0].Body.(map[string]any)
	if body["dir"] != "<rundir>/computer/work" || body["n"] != json.Number("3") {
		t.Fatalf("body %v", body)
	}
}
