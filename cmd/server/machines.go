package main

import (
	"net"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/host/wire"
)

// DefaultMachineDownloadURL is the old machines.download_url default: the
// project's latest client release.
const DefaultMachineDownloadURL = "https://github.com/Vickko/devops-backend-private/releases/latest/download"

// machinesOf is the old machines section as user machines' options; nil
// when it is off. applyOldSections has validated and defaulted it.
func machinesOf(f *deployFile) *wire.Machines {
	if f == nil || !f.Machines.Enabled {
		return nil
	}
	m := f.Machines
	out := &wire.Machines{
		MaxMachinesPerUser: m.MaxMachinesPerUser, MaxMessageBytes: m.MaxMessageBytes,
		PingInterval:       time.Duration(m.PingIntervalSeconds) * time.Second,
		PairingStartsPerIP: m.PairingStartsPerIPMinute, PairingStarts: m.PairingStartsPerMinute,
		PairingLookupsPerUser: m.PairingLookupsPerUserMinute,
		DownloadURL:           strings.TrimRight(m.DownloadURL, "/"),
	}
	if out.DownloadURL == "" {
		out.DownloadURL = DefaultMachineDownloadURL
	}
	if g := m.PendingGraceSeconds; g != nil {
		grace := time.Duration(*g) * time.Second
		out.Grace = &grace
	}
	for _, raw := range m.TrustedProxies {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(raw)); err == nil {
			out.TrustedProxies = append(out.TrustedProxies, n)
		}
	}
	return out
}
