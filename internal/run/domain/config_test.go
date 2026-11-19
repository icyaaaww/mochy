package domain

import (
	"errors"
	"reflect"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func TestConfigCodec(t *testing.T) {
	c := ConfigSnapshot{Body: []byte(`{"model":"m"}`), Hash: []byte{1, 2}, Mode: agentdomain.ModeAgent, FgWindow: time.Minute}
	b, err := EncodeTurnConfig(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := DecodeTurnConfig(b)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	for _, bad := range []string{`{`, `{"v":2}`} {
		if _, _, err := DecodeTurnConfig([]byte(bad)); !errors.Is(err, ErrInvalidRun) {
			t.Errorf("DecodeTurnConfig(%s) = %v", bad, err)
		}
	}
}

// A queued turn's config carries no schema; one the previous release
// queued, which does, still reads.
func TestConfigBytes(t *testing.T) {
	c := ConfigSnapshot{Body: []byte("{}"), Hash: []byte{1}, Mode: agentdomain.ModeChat, FgWindow: time.Second}
	b, err := EncodeTurnConfig(c, nil)
	if want := `{"v":1,"body":"e30=","hash":"AQ==","mode":"chat","fg_window":1000000000}`; err != nil || string(b) != want {
		t.Fatalf("EncodeTurnConfig = %s, %v; want %s", b, err, want)
	}
	old := `{"v":1,"body":"e30=","hash":"AQ==","schema":1,"mode":"chat","fg_window":1000000000}`
	if got, _, err := DecodeTurnConfig([]byte(old)); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("previous release's bytes = %+v, %v; want %+v", got, err, c)
	}
}

func TestTurnConfigMountRoundTrip(t *testing.T) {
	c := ConfigSnapshot{Body: []byte(`{"model":"m"}`), Hash: []byte{3}, Mode: agentdomain.ModeAgent, FgWindow: time.Minute}
	m := kernel.MachineID("m-user")
	var detach kernel.MachineID
	for _, want := range []*kernel.MachineID{nil, &detach, &m} {
		b, err := EncodeTurnConfig(c, want)
		if err != nil {
			t.Fatal(err)
		}
		gotCfg, gotMount, err := DecodeTurnConfig(b)
		if err != nil || !reflect.DeepEqual(gotCfg, c) {
			t.Fatalf("DecodeTurnConfig(%v) cfg = %+v, %v", want, gotCfg, err)
		}
		if (gotMount == nil) != (want == nil) || (want != nil && *gotMount != *want) {
			t.Fatalf("DecodeTurnConfig(%v) mount = %v, want %v (json=%s)", want, gotMount, want, b)
		}
	}
}
