package domain

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The chat image types are one rule on both sides: the web client's
// chatImages.test.ts reads the same file against its own list.
func TestChatImageTypesAreTheSharedList(t *testing.T) {
	b, err := os.ReadFile("testdata/chat-image-types.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared []string
	if err := json.Unmarshal(b, &shared); err != nil {
		t.Fatal(err)
	}
	var own []string
	for mt := range imageExt {
		own = append(own, mt)
	}
	slices.Sort(shared)
	slices.Sort(own)
	if !slices.Equal(own, shared) {
		t.Fatalf("chat image types = %v, testdata/chat-image-types.json = %v", own, shared)
	}
}
