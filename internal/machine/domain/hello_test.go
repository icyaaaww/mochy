package domain

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"
)

func pairedMachine(t *testing.T) (*Machine, ed25519.PrivateKey) {
	t.Helper()
	pub, priv := testKey(2)
	m := NewPairedMachine(MachinePaired{Owner: "alice", MachineID: machineIDOf(pub), PublicKey: pub, Fingerprint: FingerprintOf(pub), Name: "box"})
	return m, priv
}

func TestVerifyHello(t *testing.T) {
	m, priv := pairedMachine(t)
	local := NewLocalMachine("alice", "inst1", Metadata{Hostname: "me"})
	v := ProtocolVersion{1, 0}
	nonce := Nonce{Value: []byte("n0nce"), ExpiresAt: t0.Add(time.Minute)}
	good := ed25519.Sign(priv, HelloSigningBytes(nonce.Value, m.ID(), v))
	hello := HelloFrame{Machine: m.ID(), Version: v, Capabilities: Capabilities{Exec: true}}
	tests := []struct {
		name  string
		m     *Machine
		tr    Transport
		n     Nonce
		sig   []byte
		hello HelloFrame
		now   time.Time
		want  error
	}{
		{"paired ws signed", m, TransportWS, nonce, good, hello, t0, nil},
		{"paired inproc", m, TransportInproc, nonce, good, hello, t0, ErrTransportMismatch},
		{"bad signature", m, TransportWS, nonce, []byte("x"), hello, t0, ErrBadSignature},
		{"signature for other version", m, TransportWS, nonce, good, HelloFrame{Machine: m.ID(), Version: ProtocolVersion{1, 1}}, t0, ErrBadSignature},
		{"nonce expired", m, TransportWS, nonce, good, hello, t0.Add(time.Minute), ErrBadSignature},
		{"other machine", m, TransportWS, nonce, good, HelloFrame{Machine: "other", Version: v}, t0, ErrWrongMachine},
		{"local inproc unsigned", local, TransportInproc, Nonce{}, nil, HelloFrame{Machine: local.ID(), Version: v}, t0, nil},
		{"local over ws", local, TransportWS, nonce, nil, HelloFrame{Machine: local.ID(), Version: v}, t0, ErrTransportMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := VerifyHello(tt.m, tt.tr, tt.n, tt.sig, tt.hello, tt.now)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestApplyHelloChangesOnlyOnDifference(t *testing.T) {
	m, priv := pairedMachine(t)
	n := Nonce{Value: []byte("n"), ExpiresAt: t0.Add(time.Minute)}
	hello := HelloFrame{Machine: m.ID(), Version: ProtocolVersion{1, 0}, Capabilities: Capabilities{Exec: true}}
	vh, err := VerifyHello(m, TransportWS, n, ed25519.Sign(priv, HelloSigningBytes(n.Value, m.ID(), hello.Version)), hello, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := m.ApplyHello(vh); !changed {
		t.Fatal("first hello did not change")
	}
	if _, changed := m.ApplyHello(vh); changed {
		t.Fatal("same hello changed again")
	}
	if !m.LastSeen().Equal(t0) {
		t.Fatalf("last seen %v", m.LastSeen())
	}
	// A later hello is a new sighting, and takes the daemon's report.
	hello.Meta = Metadata{DisplayName: "ignored", Hostname: "box2\u202e", OS: "linux", Arch: "arm64", DaemonVersion: "0.7.0",
		WorkDir: "/home/me\u202e", Shell: "/bin/bash"}
	vh, err = VerifyHello(m, TransportWS, n, ed25519.Sign(priv, HelloSigningBytes(n.Value, m.ID(), hello.Version)), hello, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := m.ApplyHello(vh); !changed || !m.LastSeen().Equal(t0.Add(time.Second)) {
		t.Fatalf("later hello changed=%v seen %v", changed, m.LastSeen())
	}
	if got := m.Metadata(); got.Hostname != "box2" || got.OS != "linux" || got.Arch != "arm64" || got.DaemonVersion != "0.7.0" ||
		got.DisplayName != "" || got.WorkDir != "/home/me" || got.Shell != "/bin/bash" {
		t.Fatalf("meta %+v", got)
	}
	// A partial reconnect hello omitting WorkDir and Shell preserves prior values.
	hello.Meta = Metadata{Hostname: "box2", OS: "linux", Arch: "arm64"}
	vh, err = VerifyHello(m, TransportWS, n, ed25519.Sign(priv, HelloSigningBytes(n.Value, m.ID(), hello.Version)), hello, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := m.ApplyHello(vh); !changed {
		t.Fatal("partial reconnect at new time did not update lastSeen")
	}
	if got := m.Metadata(); got.WorkDir != "/home/me" || got.Shell != "/bin/bash" || got.DaemonVersion != "0.7.0" {
		t.Fatalf("partial reconnect wiped metadata: %+v", got)
	}
	// Reporting a new non-empty WorkDir updates it without touching Shell.
	hello.Meta = Metadata{WorkDir: "/srv/app"}
	vh, err = VerifyHello(m, TransportWS, n, ed25519.Sign(priv, HelloSigningBytes(n.Value, m.ID(), hello.Version)), hello, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := m.ApplyHello(vh); !changed {
		t.Fatal("non-empty WorkDir update at same timestamp must report changed")
	}
	if got := m.Metadata(); got.WorkDir != "/srv/app" || got.Shell != "/bin/bash" {
		t.Fatalf("updated metadata = %+v", got)
	}
}

func TestRevokedMachine(t *testing.T) {
	m, _ := pairedMachine(t)
	if _, err := m.Revoke(kernelPrincipal("bob"), t0); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("revoke by other owner: %v", err)
	}
	if _, err := m.Revoke(alice, t0); err != nil {
		t.Fatal(err)
	}
	if err := CheckPairable(m.Fingerprint(), m); !errors.Is(err, ErrKeyRevoked) {
		t.Fatalf("re-pair revoked key: %v", err)
	}
	local := NewLocalMachine("alice", "i", Metadata{})
	if _, err := local.Revoke(alice, t0); !errors.Is(err, ErrLocalMachineImmutable) {
		t.Fatalf("revoke local: %v", err)
	}
}

func TestNegotiate(t *testing.T) {
	sup := Supported{Min: ProtocolVersion{1, 0}, Max: ProtocolVersion{1, 3}}
	tests := []struct {
		client, want ProtocolVersion
		ok           bool
	}{
		{ProtocolVersion{1, 2}, ProtocolVersion{1, 2}, true},
		{ProtocolVersion{1, 9}, ProtocolVersion{1, 3}, true},
		{ProtocolVersion{2, 0}, ProtocolVersion{}, false},
		{ProtocolVersion{0, 9}, ProtocolVersion{}, false},
	}
	for _, tt := range tests {
		got, err := Negotiate(tt.client, sup)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("Negotiate(%v) = %v, %v", tt.client, got, err)
		}
	}
}

// A server that writes version current speaks every minor of that major up
// to it, and a client of the same major negotiates the lower of the two.
func TestSupportedThrough(t *testing.T) {
	s := SupportedThrough(ProtocolVersion{Major: 2, Minor: 3})
	if s.Min != (ProtocolVersion{Major: 2}) || s.Max != (ProtocolVersion{Major: 2, Minor: 3}) {
		t.Fatalf("range %+v", s)
	}
	for _, tt := range []struct {
		client ProtocolVersion
		want   ProtocolVersion
		err    bool
	}{
		{ProtocolVersion{Major: 2, Minor: 0}, ProtocolVersion{Major: 2, Minor: 0}, false},
		{ProtocolVersion{Major: 2, Minor: 9}, ProtocolVersion{Major: 2, Minor: 3}, false},
		{ProtocolVersion{Major: 1, Minor: 5}, ProtocolVersion{}, true},
		{ProtocolVersion{Major: 3}, ProtocolVersion{}, true},
	} {
		got, err := Negotiate(tt.client, s)
		if (err != nil) != tt.err || got != tt.want {
			t.Errorf("client %+v: got %+v, %v", tt.client, got, err)
		}
	}
}

func TestProtocolVersionAtLeast(t *testing.T) {
	for _, tt := range []struct {
		a, b ProtocolVersion
		want bool
	}{
		{ProtocolVersion{1, 2}, ProtocolVersion{1, 2}, true},
		{ProtocolVersion{1, 3}, ProtocolVersion{1, 2}, true},
		{ProtocolVersion{2, 0}, ProtocolVersion{1, 9}, true},
		{ProtocolVersion{1, 1}, ProtocolVersion{1, 2}, false},
		{ProtocolVersion{1, 0}, ProtocolVersion{1, 1}, false},
		{ProtocolVersion{0, 9}, ProtocolVersion{1, 0}, false},
	} {
		if got := tt.a.AtLeast(tt.b); got != tt.want {
			t.Errorf("%+v.AtLeast(%+v) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}
