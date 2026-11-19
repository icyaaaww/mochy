package archtest

import (
	"fmt"
	"go/types"
	"slices"
	"sort"
	"strings"
)

// impl is one production type that implements an interface another
// package declares. Names are "pkg.Name" with logical package paths; a
// function-local type is named after its function's package.
type impl struct {
	iface, ifacePkg string
	typ, typPkg     string
	// holds are the other contexts' data packages whose types are fields
	// of the implementing type.
	holds []string
}

// impls are every implements relation across packages in t: a named
// non-interface type T in package Q whose value or pointer method set
// covers an interface declared in package P ≠ Q (types.Implements, so
// parameter and result types count, and unexported types are included).
// Test-only packages take no part on either side.
func impls(t *typed) []impl {
	var out []impl
	for _, p := range sortedKeys(t.ifaces) {
		if testOnly(p) {
			continue
		}
		for _, itn := range t.ifaces[p] {
			it := itn.Type().Underlying().(*types.Interface)
			for _, q := range sortedKeys(t.types) {
				if q == p || testOnly(q) {
					continue
				}
				for _, tn := range t.types[q] {
					if !hasMethod(tn.Type(), it.Method(0)) {
						continue
					}
					if types.Implements(tn.Type(), it) || types.Implements(types.NewPointer(tn.Type()), it) {
						out = append(out, impl{iface: p + "." + itn.Name(), ifacePkg: p, typ: q + "." + tn.Name(), typPkg: q,
							holds: heldData(t, q, tn)})
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].iface != out[j].iface {
			return out[i].iface < out[j].iface
		}
		return out[i].typ < out[j].typ
	})
	return out
}

// heldData are the data packages of contexts other than q's that the
// fields of tn, a struct, have a type of.
func heldData(t *typed, q string, tn *types.TypeName) []string {
	st, ok := tn.Type().Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var out []string
	for f := range st.Fields() {
		ft := f.Type()
		if ptr, ok := ft.(*types.Pointer); ok {
			ft = ptr.Elem()
		}
		named, ok := ft.(*types.Named)
		if !ok || named.Obj().Pkg() == nil {
			continue
		}
		lp, ok := t.paths[named.Obj().Pkg()]
		if ok && layered(lp) && role(lp) == "data" && unit(lp) != unit(q) && !slices.Contains(out, lp) {
			out = append(out, lp)
		}
	}
	return out
}

// hasMethod is a cheap filter before types.Implements: T or *T has a
// method, own or promoted, named like m.
func hasMethod(t types.Type, m *types.Func) bool {
	obj, _, _ := types.LookupFieldOrMethod(t, true, m.Pkg(), m.Name())
	_, ok := obj.(*types.Func)
	return ok
}

// upward: a context implements an interface that a context of a lower or
// the same layer declares (an L0 definition package excepted: providing its seams is what it is
// for). That is a call from the lower context into the higher one, an
// edge the import rule cannot see. It is allowed only for an interface in
// points, the registration points. The second result is every interface
// with such an implementation, to find stale entries.
func upward(is []impl, points map[string]string) (out []string, seen map[string]bool) {
	seen = map[string]bool{}
	for _, i := range is {
		p, q := i.ifacePkg, i.typPkg
		if !layered(p) || !layered(q) || composition(p) || composition(q) || layerOf(p) == 0 ||
			unit(p) == unit(q) || layerOf(q) < layerOf(p) {
			continue
		}
		seen[i.iface] = true
		if _, ok := points[i.iface]; !ok {
			out = append(out, fmt.Sprintf("upward: %s (L%d) implements %s (L%d)", i.typ, layerOf(q), i.iface, layerOf(p)))
		}
	}
	return out, seen
}

// dataOnly: an interface whose implementations outside its own context
// are all another context's data types. The declaring context then calls
// that data layer through a structural type, which the import rule forbids
// it to import. An L0 definition package is excepted, as in upward: it
// declares seams and calls nothing.
func dataOnly(is []impl) []string {
	by := map[string][]string{}
	other := map[string]bool{}
	for _, i := range is {
		p, q := i.ifacePkg, i.typPkg
		if !layered(p) || !layered(q) || composition(p) || composition(q) || layerOf(p) == 0 || unit(p) == unit(q) {
			continue
		}
		by[i.iface] = append(by[i.iface], i.typ)
		other[i.iface] = other[i.iface] || role(q) != "data"
	}
	var out []string
	for _, k := range sortedKeys(by) {
		if !other[k] {
			out = append(out, fmt.Sprintf("data-only: %s is implemented outside its context only by %s", k, strings.Join(by[k], ", ")))
		}
	}
	return out
}

// adapters: a composition-root type, exported or not, implements an
// interface a context declares, or implements a port host/compat declares
// by reading another context's data package. host and cmd construct and
// wire; a type that translates one context's port into another's calls,
// or answers compat from a context's rows, is a rule without an owner
// (red line 6).
func adapters(is []impl) []string {
	var out []string
	for _, i := range is {
		switch {
		case !composition(i.typPkg):
		case layered(i.ifacePkg) && !composition(i.ifacePkg):
			out = append(out, fmt.Sprintf("adapter: %s implements %s", i.typ, i.iface))
		case hasPrefixPath(i.ifacePkg, "host/compat") && len(i.holds) > 0:
			out = append(out, fmt.Sprintf("adapter: %s implements %s over %s", i.typ, i.iface, strings.Join(i.holds, ", ")))
		}
	}
	return out
}
