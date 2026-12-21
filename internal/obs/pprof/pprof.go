// Package pprof provides a loopback-only diagnostic HTTP server serving
// net/http/pprof endpoints and an optional hot-swappable /metrics handler.
// It is kept in a subpackage of obs so L0 business contexts importing obs do
// not trigger net/http/pprof's init() side effect on http.DefaultServeMux.
package pprof

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrNotLoopback is returned when a pprof listen address is not a loopback
// host:port pair.
var ErrNotLoopback = errors.New("pprof address must be loopback")

// CheckLoopbackAddr validates addr for the diagnostic pprof server. An empty
// string is allowed and disables the server. Non-empty addresses must be a
// host:port pair whose host is "localhost" or a loopback IP address.
func CheckLoopbackAddr(addr string) error {
	if addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%w: %q: %v", ErrNotLoopback, addr, err)
	}
	if port == "" {
		return fmt.Errorf("%w: %q: missing port", ErrNotLoopback, addr)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.Unmap().IsLoopback() {
		return fmt.Errorf("%w: %q", ErrNotLoopback, addr)
	}
	return nil
}

// Server serves /debug/pprof/* and an optional hot-swappable /metrics
// endpoint on a loopback listener.
type Server struct {
	ln        net.Listener
	srv       *http.Server
	metrics   atomic.Pointer[http.Handler]
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// Start validates addr with CheckLoopbackAddr, binds the loopback listener,
// enables block and mutex profiling, and starts serving pprof and /metrics.
// When addr is "", Start returns (nil, nil) without starting a server.
func Start(addr string) (*Server, error) {
	if err := CheckLoopbackAddr(addr); err != nil {
		return nil, err
	}
	if addr == "" {
		return nil, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("pprof listen %q: %w", addr, err)
	}

	s := &Server{
		ln:   ln,
		done: make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.Handle("/debug/pprof/cmdline", http.NotFoundHandler())
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	mux.HandleFunc("/metrics", s.serveMetrics)

	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	runtime.SetBlockProfileRate(int(10 * time.Microsecond))
	runtime.SetMutexProfileFraction(10)

	go func() {
		defer close(s.done)
		defer func() {
			if r := recover(); r != nil {
				slog.Error("pprof server panicked", "panic", r)
			}
		}()
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("pprof server stopped", "err", err)
		}
	}()

	return s, nil
}

// Addr returns the bound listener address, or "" on a nil receiver.
func (s *Server) Addr() string {
	if s == nil || s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// SetMetrics atomically installs or clears the /metrics handler. Safe on a nil
// receiver; setting nil causes /metrics to respond 404.
func (s *Server) SetMetrics(h http.Handler) {
	if s == nil {
		return
	}
	if h == nil {
		s.metrics.Store(nil)
		return
	}
	s.metrics.Store(&h)
}

// Close shuts down the server and resets runtime block and mutex profiling.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.closeErr = s.srv.Close()
		<-s.done
		runtime.SetBlockProfileRate(0)
		runtime.SetMutexProfileFraction(0)
	})
	return s.closeErr
}

func (s *Server) serveMetrics(w http.ResponseWriter, r *http.Request) {
	hp := s.metrics.Load()
	if hp == nil || *hp == nil {
		http.NotFound(w, r)
		return
	}
	(*hp).ServeHTTP(w, r)
}
