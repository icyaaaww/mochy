package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/work/domain"
)

var noop = handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
	return domain.Outcome{Kind: domain.OutcomeSucceeded}
})

func TestEnqueue(t *testing.T) {
	e := newEnv(t, noop, 1)
	ctx := context.Background()
	q := e.queue()
	if _, _, err := q.EnqueueTx(ctx, nil, EnqueueReq{Kind: "nope", Payload: []byte("p")}); !errors.Is(err, domain.ErrUnknownKind) {
		t.Fatalf("unknown kind: %v", err)
	}
	id, created, err := q.EnqueueTx(ctx, nil, EnqueueReq{Kind: "k", Key: "dk", Payload: []byte("p"), Due: testStart.Add(time.Hour)})
	if err != nil || !created {
		t.Fatalf("first: %v %v", created, err)
	}
	if fk := e.items.fence(id); fk != "work:"+string(id) || len(id) != 32 {
		t.Fatalf("id %q fence key %q", id, fk)
	}
	again, created, err := q.EnqueueTx(ctx, nil, EnqueueReq{Kind: "k", Key: "dk", Payload: []byte("other")})
	if err != nil || created || again != id {
		t.Fatalf("dedupe: %q %v %v", again, created, err)
	}
	if s := e.items.item(id); !s.Due.Equal(testStart) || string(s.Payload) != "p" {
		t.Fatalf("merged wake: due %v payload %q", s.Due, s.Payload)
	}
	other, created, _ := q.EnqueueTx(ctx, nil, EnqueueReq{Kind: "k", Payload: []byte("p")})
	if !created || other == id {
		t.Fatal("empty key deduplicated")
	}
}

func TestEnqueueDeclaredFenceKey(t *testing.T) {
	e := newEnv(t, noop, 1)
	spec := testKindSpec()
	spec.FenceKey = func(_ domain.ItemID, p []byte) string { return "branch:" + string(p) }
	if err := e.kinds.Register(KindReg{Name: "run", Spec: spec, Handler: noop, MaxConcurrent: 1}); err != nil {
		t.Fatal(err)
	}
	q := e.queue()
	id, _, err := q.EnqueueTx(context.Background(), nil, EnqueueReq{Kind: "run", Payload: []byte("b1")})
	if err != nil || e.items.fence(id) != "branch:b1" {
		t.Fatalf("fence key %q %v", e.items.fence(id), err)
	}
	spec.FenceKey = func(domain.ItemID, []byte) string { return "" }
	e.kinds.Register(KindReg{Name: "bad", Spec: spec, Handler: noop, MaxConcurrent: 1})
	if _, _, err := q.EnqueueTx(context.Background(), nil, EnqueueReq{Kind: "bad", Payload: []byte("p")}); !errors.Is(err, domain.ErrInvalidFenceKey) {
		t.Fatalf("empty fence key: %v", err)
	}
}

func TestItemRefValidate(t *testing.T) {
	cases := []struct {
		ref ItemRef
		ok  bool
	}{
		{RefID("i"), true},
		{RefKey("k", "dk"), true},
		{ItemRef{}, false},
		{ItemRef{ID: "i", Kind: "k", Key: "dk"}, false},
		{ItemRef{Kind: "k"}, false},
		{ItemRef{ID: "i", Key: "dk"}, false},
	}
	for _, c := range cases {
		if err := c.ref.Validate(); (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrInvalidRef)) {
			t.Fatalf("%+v: %v", c.ref, err)
		}
	}
}

func TestRegister(t *testing.T) {
	bad := testKindSpec()
	bad.MaxAttempts = -1
	cases := []struct {
		name string
		reg  KindReg
		want error
	}{
		{"ok", KindReg{Name: "a", Spec: testKindSpec(), Handler: noop, MaxConcurrent: 1}, nil},
		{"duplicate", KindReg{Name: "a", Spec: testKindSpec(), Handler: noop, MaxConcurrent: 1}, domain.ErrInvalidSpec},
		{"bad spec", KindReg{Name: "b", Spec: bad, Handler: noop, MaxConcurrent: 1}, domain.ErrInvalidSpec},
		{"no handler", KindReg{Name: "c", Spec: testKindSpec(), MaxConcurrent: 1}, domain.ErrInvalidSpec},
		{"no slots", KindReg{Name: "d", Spec: testKindSpec(), Handler: noop}, domain.ErrInvalidSpec},
	}
	r := NewRegistry()
	for _, c := range cases {
		if err := r.Register(c.reg); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := r.Lookup("b"); !errors.Is(err, domain.ErrUnknownKind) {
		t.Fatalf("rejected kind registered: %v", err)
	}
	if names := r.Names(); len(names) != 1 || names[0] != "a" {
		t.Fatalf("names %v", names)
	}
}
