package query

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/store"
)

type result struct {
	n   int64
	err error
}

func (r result) RowsAffected() (int64, error) { return r.n, r.err }

func TestExpectOne(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		r    result
		want error
	}{
		{result{n: 1}, nil},
		{result{n: 0}, store.ErrVersionConflict},
		{result{n: 2}, store.ErrVersionConflict},
		{result{err: boom}, boom},
	}
	for _, c := range cases {
		if err := ExpectOne(c.r); !errors.Is(err, c.want) {
			t.Errorf("ExpectOne(%+v) = %v, want %v", c.r, err, c.want)
		}
	}
}

func TestPick(t *testing.T) {
	if got := Pick(store.EnginePG, "p", "s"); got != "p" {
		t.Errorf("pg: %q", got)
	}
	if got := Pick(store.EngineSQLite, "p", "s"); got != "s" {
		t.Errorf("sqlite: %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("unknown engine did not panic")
		}
	}()
	Pick("mysql", "p", "s")
}
