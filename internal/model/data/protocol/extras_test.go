package protocol_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/data/protocol"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// The old history kept the response id the openai client returns.
func TestRegisterExtrasKeepsRequestID(t *testing.T) {
	r := wire.NewRegistry()
	if err := protocol.RegisterExtras(r); err != nil {
		t.Fatal(err)
	}
	srv := fakeoai.New(t, fakeoai.Reply{Content: []string{"ok"}})
	a := newAttempt(t, srv, newUpstream(srv), app.ModelConfig{Origin: "ch-1/gpt-test"})
	m, err := a.client.Generate(context.Background(), history())
	if err != nil {
		t.Fatal(err)
	}
	x, err := r.Encode("ch-1/gpt-test", m.Extra)
	if err != nil {
		t.Fatal(err)
	}
	back, err := r.Decode(x)
	if err != nil {
		t.Fatal(err)
	}
	id, ok := back["openai-request-id"].(string)
	if !ok || id == "" {
		t.Fatalf("decoded extras = %v, want a non-empty openai-request-id", back)
	}
}

func TestRegisterExtrasRejectsNonString(t *testing.T) {
	r := wire.NewRegistry()
	if err := protocol.RegisterExtras(r); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Encode("o", map[string]any{"openai-request-id": 7}); err == nil {
		t.Fatal("a non-string request id was encoded")
	}
	if err := protocol.RegisterExtras(r); !errors.Is(err, wire.ErrDuplicateExtra) {
		t.Fatalf("second RegisterExtras = %v, want ErrDuplicateExtra", err)
	}
}
