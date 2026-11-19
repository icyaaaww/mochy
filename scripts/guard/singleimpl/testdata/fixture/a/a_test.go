package a

import "testing"

type fake struct{}

func (fake) P(int) error { return nil }

// testOnly is declared in a test: not counted.
type testOnly interface{ T() }

type t1 struct{}

func (t1) T() {}

func TestNothing(t *testing.T) { var _ Faked = fake{} }
