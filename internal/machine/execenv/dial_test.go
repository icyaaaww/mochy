package execenv_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"iter"
	"net"
	"strconv"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	mexec "github.com/mochyai/mochy/internal/machine/execenv"
)

type stubMachines struct {
	status domain.StatusView
	err    error
}

func (s stubMachines) GetStatus(context.Context, kernel.OwnerID, kernel.MachineID) (domain.StatusView, error) {
	return s.status, s.err
}

func (s stubMachines) Invoke(context.Context, app.InvokeRequest) iter.Seq2[domain.BodyChunk, error] {
	return func(yield func(domain.BodyChunk, error) bool) {}
}

func (s stubMachines) Defer(context.Context, kernel.OwnerID, kernel.MachineID, domain.CallID, domain.Op) error {
	return nil
}

func machineRef(owner kernel.OwnerID, machine kernel.MachineID) execenv.Ref {
	return execenv.Ref{
		Provider: mexec.ProviderID,
		Handle:   string(owner) + "/" + string(machine) + "/key/inc1",
	}
}

func TestDialLoopback_LocalIPv4AndIPv6Fallback(t *testing.T) {
	owner := kernel.OwnerID("owner-1")
	mid := kernel.MachineID("mach-1")
	p := mexec.New(stubMachines{status: domain.StatusView{
		ID:       mid,
		Owner:    owner,
		Origin:   domain.OriginLocal,
		Presence: domain.PresenceOnline,
	}}, clock{}, 0, 0)
	ref := machineRef(owner, mid)

	t.Run("ipv4", func(t *testing.T) {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go echoAll(ln)
		port := listenPort(t, ln)

		c, err := p.DialLoopback(t.Context(), ref, port)
		if err != nil {
			t.Fatalf("DialLoopback ipv4: %v", err)
		}
		defer c.Close()
		checkEcho(t, c, []byte("ping-v4"))
	})

	t.Run("ipv6 fallback on ipv4 ECONNREFUSED", func(t *testing.T) {
		ln, err := net.Listen("tcp6", "[::1]:0")
		if err != nil {
			t.Fatalf("listen tcp6: %v", err)
		}
		defer ln.Close()
		go echoAll(ln)
		port := listenPort(t, ln)

		c, err := p.DialLoopback(t.Context(), ref, port)
		if err != nil {
			t.Fatalf("DialLoopback ipv6 fallback: %v", err)
		}
		defer c.Close()
		checkEcho(t, c, []byte("ping-v6"))
	})

	t.Run("port 0 rejected", func(t *testing.T) {
		if _, err := p.DialLoopback(t.Context(), ref, 0); err == nil {
			t.Fatal("port 0 succeeded, want error")
		}
	})
}

func TestDialLoopback_RejectsLegacyPairedAndRevoked(t *testing.T) {
	owner := kernel.OwnerID("owner-1")
	mid := kernel.MachineID("mach-2")
	ref := machineRef(owner, mid)

	paired := mexec.New(stubMachines{status: domain.StatusView{
		ID:       mid,
		Owner:    owner,
		Origin:   domain.OriginPaired,
		Presence: domain.PresenceOnline,
	}}, clock{}, 0, 0)
	if _, err := paired.DialLoopback(t.Context(), ref, 8080); !errors.Is(err, execenv.ErrUnsupported) {
		t.Fatalf("paired DialLoopback err = %v, want ErrUnsupported", err)
	}

	revoked := mexec.New(stubMachines{status: domain.StatusView{
		ID:       mid,
		Owner:    owner,
		Origin:   domain.OriginLocal,
		Presence: domain.PresenceRevoked,
	}}, clock{}, 0, 0)
	if _, err := revoked.DialLoopback(t.Context(), ref, 8080); !errors.Is(err, execenv.ErrNotFound) {
		t.Fatalf("revoked DialLoopback err = %v, want ErrNotFound", err)
	}

	wrongProvider := execenv.Ref{Provider: "docker", Handle: ref.Handle}
	if _, err := paired.DialLoopback(t.Context(), wrongProvider, 8080); !errors.Is(err, execenv.ErrNotFound) {
		t.Fatalf("wrong provider err = %v, want ErrNotFound", err)
	}
}

func listenPort(t *testing.T, ln net.Listener) uint16 {
	t.Helper()
	_, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(p, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	return uint16(n)
}

func echoAll(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			_, _ = io.Copy(c, c) // test echo server
		}()
	}
}

func checkEcho(t *testing.T, c net.Conn, msg []byte) {
	t.Helper()
	if _, err := c.Write(msg); err != nil {
		t.Fatalf("write: %v", err)
	}
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		if err := cw.CloseWrite(); err != nil {
			t.Fatalf("CloseWrite: %v", err)
		}
	}
	got, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("got %q, want %q", got, msg)
	}
}
