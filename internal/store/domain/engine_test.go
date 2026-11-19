package domain

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestEngineOf(t *testing.T) {
	cases := []struct {
		dsn     string
		want    Engine
		wantErr error
	}{
		{"postgres://u@h/db", EnginePG, nil},
		{"postgresql://u@h/db", EnginePG, nil},
		{"PostgreSQL://u@h/db", EnginePG, nil},
		{"sqlite:/var/state", EngineSQLite, nil},
		{"mysql://h/db", "", ErrUnknownEngine},
		{"no-scheme", "", ErrUnknownEngine},
	}
	for _, c := range cases {
		got, err := EngineOf(c.dsn)
		if got != c.want || !errors.Is(err, c.wantErr) {
			t.Errorf("EngineOf(%q) = %q, %v; want %q, %v", c.dsn, got, err, c.want, c.wantErr)
		}
	}
}

func TestEngineCaps(t *testing.T) {
	if c := EnginePG.Caps(); !c.MultiProcess || !c.CrossProcessHints {
		t.Errorf("pg caps = %+v", c)
	}
	if c := EngineSQLite.Caps(); c.MultiProcess || c.CrossProcessHints {
		t.Errorf("sqlite caps = %+v", c)
	}
	if err := RequireMultiProcess(EnginePG); err != nil {
		t.Errorf("pg: %v", err)
	}
	if err := RequireMultiProcess(EngineSQLite); !errors.Is(err, ErrEngineSingleProcess) {
		t.Errorf("sqlite: err = %v", err)
	}
}

func TestNames(t *testing.T) {
	ids := map[string]bool{
		"replay-01": true, "a": true, "r_1": true,
		"": false, "Upper": false, "-lead": false, "../x": false, "a/b": false,
		"a.b": false, strings.Repeat("a", 48): true, strings.Repeat("a", 49): false,
	}
	for id, ok := range ids {
		if err := IsolationID(id).Validate(); (err == nil) != ok || (err != nil && !errors.Is(err, ErrInvalidName)) {
			t.Errorf("IsolationID(%q).Validate() = %v, want ok=%v", id, err, ok)
		}
	}
	tables := map[string]bool{
		"conversation_log": true, "t1": true,
		"": false, "1t": false, "T": false, "a-b": false, "a;drop": false,
		strings.Repeat("a", 57): true, strings.Repeat("a", 58): false,
	}
	for name, ok := range tables {
		if err := ValidTable(name); (err == nil) != ok {
			t.Errorf("ValidTable(%q) = %v, want ok=%v", name, err, ok)
		}
	}
}

func TestCoalesceHints(t *testing.T) {
	hs := []Hint{
		{Topic: "a", Payload: []byte("1")},
		{Topic: "b", Payload: []byte("1")},
		{Topic: "a", Payload: []byte("1")},
		{Topic: "a", Payload: []byte("2")},
		{Topic: ResyncTopic},
		{Topic: ResyncTopic},
	}
	got, err := CoalesceHints(hs)
	if err != nil {
		t.Fatal(err)
	}
	want := []Hint{hs[0], hs[1], hs[3], hs[4]}
	if len(got) != len(want) {
		t.Fatalf("got %d hints, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Topic != want[i].Topic || !bytes.Equal(got[i].Payload, want[i].Payload) {
			t.Fatalf("hint %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	big := Hint{Topic: "a", Payload: make([]byte, MaxHintBytes+1)}
	if _, err := CoalesceHints([]Hint{hs[0], big}); !errors.Is(err, ErrHintTooLarge) {
		t.Fatalf("oversized: err = %v", err)
	}
	if err := CheckHint(Hint{Payload: make([]byte, MaxHintBytes)}); err != nil {
		t.Fatalf("at limit: err = %v", err)
	}
	if !(Hint{Topic: ResyncTopic}).IsResync() || (Hint{Topic: "a"}).IsResync() {
		t.Fatal("IsResync")
	}
}
