package main

import (
	"fmt"

	obspprof "github.com/mochyai/mochy/internal/obs/pprof"
)

// ErrPprofNotLoopback: --pprof-addr must name a loopback address.
var ErrPprofNotLoopback = obspprof.ErrNotLoopback

// checkPprofAddr accepts "" (off) or a host:port whose host is a loopback
// IP or localhost.
func checkPprofAddr(addr string) error {
	if err := obspprof.CheckLoopbackAddr(addr); err != nil {
		return fmt.Errorf("server: --pprof-addr: %w", err)
	}
	return nil
}

// startPprof serves net/http/pprof and optional /metrics on addr and turns on
// block and mutex sampling, which cost nothing while the listener is off.
func startPprof(addr string) (*obspprof.Server, error) {
	srv, err := obspprof.Start(addr)
	if err != nil {
		return nil, fmt.Errorf("server: pprof: %w", err)
	}
	return srv, nil
}
