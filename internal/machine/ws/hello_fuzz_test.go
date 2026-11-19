package ws

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/machine/proto"
)

func FuzzHelloIn(f *testing.F) {
	for _, seed := range []struct{ id, call string }{{"machine", "call"}, {"", ""}, {"../machine", "a/b"}, {"机器", "调用"}} {
		f.Add(seed.id, seed.call)
	}
	f.Fuzz(func(t *testing.T, id, call string) {
		_, err := helloIn(&proto.Hello{MachineID: id, Open: []string{call}})
		if err != nil && !errors.Is(err, proto.ErrMalformed) {
			t.Fatalf("untyped hello error: %v", err)
		}
	})
}
