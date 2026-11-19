package norm

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// rankVersions replaces every activity version (activities.<tree>.version)
// with its rank among the distinct versions seen for that tree anywhere in
// v, from 1. The old frontend only takes increasing versions, so the order
// is the contract and the absolute count is not.
func rankVersions(v any) {
	seen := map[string]map[string]float64{}
	eachActivity(v, func(tree string, act map[string]any) {
		if n, ok := act["version"].(json.Number); ok {
			f, err := n.Float64()
			if err != nil {
				return
			}
			if seen[tree] == nil {
				seen[tree] = map[string]float64{}
			}
			seen[tree][n.String()] = f
		}
	})
	ranks := map[string]map[string]json.Number{}
	for tree, vs := range seen {
		keys := make([]string, 0, len(vs))
		for k := range vs {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return vs[keys[i]] < vs[keys[j]] })
		ranks[tree] = map[string]json.Number{}
		for i, k := range keys {
			ranks[tree][k] = json.Number(strconv.Itoa(i + 1))
		}
	}
	eachActivity(v, func(tree string, act map[string]any) {
		if n, ok := act["version"].(json.Number); ok {
			if r, ok := ranks[tree][n.String()]; ok {
				act["version"] = r
			}
		}
	})
}

// eachActivity calls f with every tree entry of every "activities" map.
func eachActivity(v any, f func(tree string, act map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if acts, ok := e.(map[string]any); ok && k == "activities" {
				for tree, a := range acts {
					if act, ok := a.(map[string]any); ok {
						f(tree, act)
					}
				}
			}
			eachActivity(e, f)
		}
	case []any:
		for _, e := range x {
			eachActivity(e, f)
		}
	}
}

// signedURL reports whether s is a whole http(s) URL with a query, and if
// so returns it as scheme, <host> and path, without the query: a signature
// and its expiry differ per run, the object it names does not.
func (n *Normalizer) signedURL(s string) (string, bool) {
	if strings.ContainsAny(s, " \n\t") || !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.RawQuery == "" || u.Host == "" {
		return "", false
	}
	return u.Scheme + "://<host>" + n.rewrite(u.EscapedPath()), true
}
