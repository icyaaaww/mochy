package norm

import (
	"regexp"
	"sort"
	"strings"
)

// The old system hands its tool outputs to eino, which marshals them with
// sonic. Under the Go versions sonic's JIT supports (the old Dockerfile's
// 1.26) sonic writes a Go map in iteration order, so an environment's Meta
// ("arch", "hostname", "name", "os", "shell") reads in a different member
// order on every run of the old server; under a newer Go sonic falls back
// to encoding/json and the order is sorted. The order of a map is no
// behaviour of either system, so the members of Meta are sorted before the
// text is compared. Struct fields keep their order: that is deterministic
// and the model reads it.
var (
	metaMember = `"(?:[^"\\]|\\.)*":"(?:[^"\\]|\\.)*"`
	metaRE     = regexp.MustCompile(`"Meta":\{(` + metaMember + `(?:,` + metaMember + `)*)\}`)
	memberRE   = regexp.MustCompile(metaMember)
)

// sortMeta returns s with the members of every "Meta":{…} object of string
// values in key order.
func sortMeta(s string) string {
	if !strings.Contains(s, `"Meta":{`) {
		return s
	}
	return metaRE.ReplaceAllStringFunc(s, func(obj string) string {
		members := memberRE.FindAllString(metaRE.FindStringSubmatch(obj)[1], -1)
		sort.Strings(members)
		return `"Meta":{` + strings.Join(members, ",") + `}`
	})
}
