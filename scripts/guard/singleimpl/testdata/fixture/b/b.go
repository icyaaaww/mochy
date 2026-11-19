// Package b implements a's interfaces from outside.
package b

// Both has Inner's B promoted, and R on its pointer.
type Both struct{ Inner }

type Inner struct{}

func (Inner) B() {}

func (*Both) R(...string) {}

// NotHidden has a method named h, but of this package.
type NotHidden struct{}

func (NotHidden) h() {}

// Viewer takes a callback whose parameter is named; ViewA names it, ViewB
// does not. They are the same type to Go, so Viewer has two implementations.
type Viewer interface {
	View(fn func(n int) error) error
}

type ViewA struct{}

func (ViewA) View(fn func(n int) error) error { return fn(0) }

type ViewB struct{}

func (ViewB) View(fn func(int) error) error { return fn(0) }
