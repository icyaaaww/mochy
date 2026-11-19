package app

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestRunUseStoredBytes: a memory_runs row written before RunUse had tags
// reads back whole, and a use is still written as those bytes.
func TestRunUseStoredBytes(t *testing.T) {
	const old = `{"Context":true,"Generate":false,"Tools":true,"Fragments":["f1","f2"]}`
	want := RunUse{Context: true, Tools: true, Fragments: []string{"f1", "f2"}}
	var got RunUse
	if err := json.Unmarshal([]byte(old), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("read old row = %+v %v, want %+v", got, err, want)
	}
	b, err := json.Marshal(want)
	if err != nil || string(b) != old {
		t.Fatalf("write = %s %v, want %s", b, err, old)
	}
}
