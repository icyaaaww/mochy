// Package a declares the interfaces the singleimpl test counts.
package a

import "context"

// One has one implementation, impl: reported.
type One interface{ M() }

type impl struct{}

func (impl) M() {}

// Two has two, one by pointer: not reported.
type Two interface{ N(ctx context.Context) int }

type X struct{}

func (X) N(context.Context) int { return 0 }

type Y struct{}

func (*Y) N(c context.Context) int { return 1 }

// Faked has a production implementation and a fake in a test: not reported.
type Faked interface{ P(x int) error }

type Real struct{}

func (Real) P(int) error { return nil }

// Base is implemented by b.Inner and, promoted, by b.Both: not reported.
type Base interface{ B() }

// Embeds needs Base's method and its own; only b.Both has both: reported.
type Embeds interface {
	Base
	R(...string)
}

// hidden's method is unexported: only H, of this package, has it, not
// b.NotHidden's h: reported.
type hidden interface{ h() }

type H struct{}

func (H) h() {}

// Constraint, Empty and Generic are not counted.
type Constraint interface {
	~int
	C()
}

type Empty interface{}

type Generic[T any] interface{ G() T }

type gen struct{}

func (gen) G() int { return 0 }

type c int

func (c) C() {}
