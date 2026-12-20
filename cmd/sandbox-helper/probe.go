package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"syscall"
	"time"
)

type probeResult struct {
	Target  string   `json:"target"`
	Kind    string   `json:"kind"`
	Outcome string   `json:"outcome"`
	Error   string   `json:"error,omitempty"`
	Addrs   []string `json:"addrs,omitempty"`
}

func runProbeNet(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("probe-net", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	tcpTarget := fs.String("tcp", "", "host:port TCP probe target")
	udpTarget := fs.String("udp", "", "host:port UDP probe target")
	dnsHost := fs.String("dns", "", "hostname to resolve via DNS")
	timeout := fs.Duration("timeout", 2*time.Second, "per-probe timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *timeout <= 0 {
		*timeout = 2 * time.Second
	}
	var results []probeResult
	if *tcpTarget != "" {
		results = append(results, probeTCP(ctx, *tcpTarget, *timeout))
	}
	if *udpTarget != "" {
		results = append(results, probeUDP(ctx, *udpTarget, *timeout))
	}
	if *dnsHost != "" {
		results = append(results, probeDNS(ctx, *dnsHost, *timeout))
	}
	if len(results) == 0 {
		return errors.New("probe-net requires at least one of --tcp, --udp, or --dns")
	}
	return json.NewEncoder(stdout).Encode(results)
}

func probeTCP(ctx context.Context, target string, timeout time.Duration) probeResult {
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(pctx, "tcp", target)
	if err == nil {
		conn.Close()
		return probeResult{Target: target, Kind: "tcp", Outcome: "ok"}
	}
	return probeResult{
		Target:  target,
		Kind:    "tcp",
		Outcome: classifyProbeErr(err),
		Error:   err.Error(),
	}
}

func probeUDP(ctx context.Context, target string, timeout time.Duration) probeResult {
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(pctx, "udp", target)
	if err != nil {
		return probeResult{
			Target:  target,
			Kind:    "udp",
			Outcome: classifyProbeErr(err),
			Error:   err.Error(),
		}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte{0}); err != nil {
		return probeResult{
			Target:  target,
			Kind:    "udp",
			Outcome: classifyProbeErr(err),
			Error:   err.Error(),
		}
	}
	var buf [64]byte
	if _, err := conn.Read(buf[:]); err != nil {
		return probeResult{
			Target:  target,
			Kind:    "udp",
			Outcome: classifyProbeErr(err),
			Error:   err.Error(),
		}
	}
	return probeResult{Target: target, Kind: "udp", Outcome: "ok"}
}

func probeDNS(ctx context.Context, host string, timeout time.Duration) probeResult {
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupHost(pctx, host)
	if err != nil {
		return probeResult{
			Target:  host,
			Kind:    "dns",
			Outcome: classifyProbeErr(err),
			Error:   err.Error(),
		}
	}
	return probeResult{Target: host, Kind: "dns", Outcome: "ok", Addrs: addrs}
}

// classifyProbeErr strictly distinguishes DROP timeouts from RST refused and
// network-unreachable errors so isolation verification never confuses RST with DROP.
func classifyProbeErr(err error) string {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "unreachable"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.ETIMEDOUT), os.IsTimeout(err):
		return "timeout"
	default:
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return "timeout"
		}
		return "error"
	}
}
