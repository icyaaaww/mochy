package app

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type fakeLock struct {
	err      error
	released bool
}

func (l *fakeLock) TryLock() (func(), error) {
	if l.err != nil {
		return nil, l.err
	}
	return func() { l.released = true }, nil
}

type fakeChannel struct {
	askErr  error
	asked   []OpenWindow
	hasDead bool
}

func (c *fakeChannel) Listen(ctx context.Context, serve func(OpenWindow) error) error {
	return serve(OpenWindow{Args: []string{"x"}})
}

func (c *fakeChannel) Ask(ctx context.Context, req OpenWindow) error {
	_, c.hasDead = ctx.Deadline()
	c.asked = append(c.asked, req)
	return c.askErr
}

func TestClaimInstance(t *testing.T) {
	errIO := errors.New("io")
	tests := []struct {
		name    string
		lockErr error
		askErr  error
		want    error
		asked   bool
	}{
		{name: "lock free", want: nil},
		{name: "held and acknowledged", lockErr: ErrInstanceLocked, want: ErrHandedOff, asked: true},
		{name: "held and silent", lockErr: ErrInstanceLocked, askErr: ErrNotResponding, want: ErrNotResponding, asked: true},
		{name: "lock fails otherwise", lockErr: errIO, want: errIO},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, c := &fakeLock{err: tt.lockErr}, &fakeChannel{askErr: tt.askErr}
			args := []string{"--state-dir", "/s"}
			in, err := ClaimInstance(t.Context(), l, c, args)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if (in != nil) != (tt.want == nil) {
				t.Fatalf("instance = %v with err %v", in, err)
			}
			if got := len(c.asked) > 0; got != tt.asked {
				t.Fatalf("asked = %v, want %v", got, tt.asked)
			}
			if tt.asked && (!slices.Equal(c.asked[0].Args, args) || !c.hasDead) {
				t.Errorf("ask = %+v, deadline %v; want the start args under ControlTimeout", c.asked[0], c.hasDead)
			}
			if in == nil {
				return
			}
			var got OpenWindow
			if err := in.ServeControl(t.Context(), func(w OpenWindow) error { got = w; return nil }); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Args, []string{"x"}) {
				t.Errorf("ServeControl handed %+v", got)
			}
			in.Release()
			if !l.released {
				t.Error("Release kept the lock")
			}
		})
	}
}
