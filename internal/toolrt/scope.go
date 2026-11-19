package toolrt

import einotool "github.com/cloudwego/eino/components/tool"

// scopeOpt is the implementation-specific option that carries a Scope.
// Only toolrt sets it, so a tool reached without WithScope sees none.
type scopeOpt struct {
	sc  Scope
	set bool
}

// WithScope passes sc to a plain eino tool as an explicit call option.
func WithScope(sc Scope) einotool.Option {
	return einotool.WrapImplSpecificOptFn(func(o *scopeOpt) {
		o.sc = sc
		o.set = true
	})
}

// ScopeOf returns the Scope passed by WithScope; the last one wins. It
// reports false when the tool was called without one.
func ScopeOf(opts ...einotool.Option) (Scope, bool) {
	o := einotool.GetImplSpecificOptions(&scopeOpt{}, opts...)
	return o.sc, o.set
}
