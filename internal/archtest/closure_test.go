package archtest

import (
	"sort"
	"strings"
)

type closure struct{ pkgs, ext []string }

// reach is the production import closure of p inside the module, with the
// third-party paths imported along the way.
func reach(m *module, p string) closure {
	seen := map[string]bool{p: true}
	ext := map[string]bool{}
	stack := []string{p}
	var c closure
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		pk, ok := m.pkgs[cur]
		if !ok {
			continue
		}
		for im := range pk.prod {
			switch {
			case im.internal && !seen[im.path]:
				seen[im.path] = true
				c.pkgs = append(c.pkgs, im.path)
				stack = append(stack, im.path)
			case !im.internal && !isStdlib(im.path):
				ext[im.path] = true
			}
		}
	}
	for e := range ext {
		c.ext = append(c.ext, e)
	}
	sort.Strings(c.pkgs)
	sort.Strings(c.ext)
	return c
}

// unitCycles reports cycles in the graph of contexts (units) built from
// production imports; Go only forbids cycles between packages.
func unitCycles(m *module) []string {
	g := map[string]map[string]bool{}
	for p, pk := range m.pkgs {
		if !layered(p) {
			continue
		}
		for im := range pk.prod {
			if im.internal && layered(im.path) && unit(im.path) != unit(p) {
				if g[unit(p)] == nil {
					g[unit(p)] = map[string]bool{}
				}
				g[unit(p)][unit(im.path)] = true
			}
		}
	}
	const (
		visiting = 1
		done     = 2
	)
	state := map[string]int{}
	var out []string
	var visit func(u string, path []string)
	visit = func(u string, path []string) {
		state[u] = visiting
		for _, v := range sortedKeys(g[u]) {
			switch state[v] {
			case visiting:
				out = append(out, "context cycle: "+strings.Join(append(path, u, v), " -> "))
			case 0:
				visit(v, append(path, u))
			}
		}
		state[u] = done
	}
	for _, u := range sortedKeys(g) {
		if state[u] == 0 {
			visit(u, nil)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
