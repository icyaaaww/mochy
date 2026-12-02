package domain

import (
	"encoding/json"

	"github.com/mochyai/mochy/internal/resourceuri"
)

// ReadNeedsWorld reports whether a Read call with JSON arguments args reads
// a native path of the environment's World. A space or attachment reference
// does not, and neither does one Read refuses before reaching the World.
// Malformed JSON defaults to true (fail-closed).
func ReadNeedsWorld(args string) bool {
	var a ReadArgs
	if err := json.Unmarshal([]byte(CallArgs(args)), &a); err != nil {
		return true
	}
	p, err := resourceuri.Parse(a.FilePath)
	return err == nil && p.Kind == resourceuri.KindPath
}
