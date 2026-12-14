package app

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func TestModelURLConfig(t *testing.T) {
	var cfg Config
	key := kernel.NewSecret("synthetic model attachment key for tests")
	for _, base := range []string{"", "/relative", "http://chat.example", "https://localhost:8080", "https://a.localhost.",
		"https://127.0.0.1", "https://127.1", "https://[::1]", "https://10.1.2.3", "https://[::ffff:127.0.0.1]", "https://chat.local",
		"https://u@chat.example", "https://chat.example?token=anything", "https://chat.example#section"} {
		if _, err := cfg.WithModelURLs(base, key); err == nil {
			t.Errorf("accepted base %q", base)
		}
	}
	if _, err := cfg.WithModelURLs("https://chat.example", kernel.NewSecret("short")); err == nil {
		t.Error("accepted short key")
	}
	if _, err := cfg.WithModelURLs("http://localhost", kernel.Secret{}); err != nil {
		t.Fatalf("disabled configuration: %v", err)
	}
}

func TestNewConfigPolicy(t *testing.T) {
	lim, err := domain.NewLimits(map[domain.Use]int64{domain.UseAttachment: 1, domain.UseEntry: 1}, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	with := func(f func(*ReclaimPolicy)) ReclaimPolicy {
		p := ReclaimPolicy{SignTTL: 5 * time.Minute, SignGetTTL: time.Hour, ReadDeadline: 2 * time.Hour,
			UploadGrace: time.Minute, ReadGrace: 2 * time.Hour}
		f(&p)
		return p
	}
	tests := []struct {
		name string
		p    ReclaimPolicy
		ok   bool
	}{
		{"valid", with(func(*ReclaimPolicy) {}), true},
		{"SignTTL equals PendingTTL", with(func(p *ReclaimPolicy) { p.SignTTL = 10 * time.Minute }), true},
		{"SignTTL over PendingTTL", with(func(p *ReclaimPolicy) { p.SignTTL = 11 * time.Minute }), false},
		{"SignTTL zero", with(func(p *ReclaimPolicy) { p.SignTTL = 0 }), false},
		{"ReadGrace below ReadDeadline", with(func(p *ReclaimPolicy) { p.ReadGrace = time.Hour }), false},
		{"ReadGrace below SignGetTTL", with(func(p *ReclaimPolicy) { p.SignGetTTL = 3 * time.Hour; p.ReadGrace = 2 * time.Hour }), false},
		{"ReadGrace equals max", with(func(p *ReclaimPolicy) { p.SignGetTTL = 2 * time.Hour }), true},
		{"SignGetTTL over blob max", with(func(p *ReclaimPolicy) { p.SignGetTTL = 8 * 24 * time.Hour; p.ReadGrace = 9 * 24 * time.Hour }), false},
		{"ReadDeadline zero", with(func(p *ReclaimPolicy) { p.ReadDeadline = 0 }), false},
		{"UploadGrace negative", with(func(p *ReclaimPolicy) { p.UploadGrace = -1 }), false},
	}
	for _, tt := range tests {
		_, err := NewConfig(lim, domain.GrantTable{}, tt.p)
		if tt.ok && err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		if !tt.ok && !errors.Is(err, ErrInvalidPolicy) {
			t.Errorf("%s: err = %v, want ErrInvalidPolicy", tt.name, err)
		}
	}
}

func TestSignTTLWithinBlobMax(t *testing.T) {
	lim, err := domain.NewLimits(map[domain.Use]int64{domain.UseAttachment: 1, domain.UseEntry: 1}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	p := testPolicy
	p.SignTTL = 20 * time.Minute
	if _, err := NewConfig(lim, domain.GrantTable{}, p); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("SignTTL over blob.MaxPutTTL: err = %v, want ErrInvalidPolicy", err)
	}
}

// The deployment's storage.presign_expiry is the life of a signed download
// and, up to the 15 minutes a pending upload waits, of a signed upload; a
// replaced object outlives both a signed download and a server-side read;
// storage.max_file_size bounds both uses (old file handler and cloud
// space).
func TestDeploymentConfig(t *testing.T) {
	tests := []struct {
		name           string
		size           int64
		expiry         time.Duration
		put, get, read time.Duration
	}{
		{"old defaults", 100 << 20, time.Hour, 15 * time.Minute, time.Hour, time.Hour},
		{"short expiry", 1 << 10, 2 * time.Minute, 2 * time.Minute, 2 * time.Minute, 10 * time.Minute},
		{"week", 5 << 30, 7 * 24 * time.Hour, 15 * time.Minute, 7 * 24 * time.Hour, 7 * 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := DeploymentConfig(tt.size, tt.expiry)
			if err != nil {
				t.Fatal(err)
			}
			if c.limits.MaxSize(domain.UseAttachment) != tt.size || c.limits.MaxSize(domain.UseEntry) != tt.size {
				t.Fatalf("sizes = %d, %d, want %d for both uses", c.limits.MaxSize(domain.UseAttachment),
					c.limits.MaxSize(domain.UseEntry), tt.size)
			}
			p := c.policy
			if c.limits.PendingTTL() != 15*time.Minute || p.SignTTL != tt.put || p.SignGetTTL != tt.get || p.ReadGrace != tt.read ||
				p.ReadDeadline != 10*time.Minute || p.UploadGrace != time.Minute {
				t.Fatalf("pending %v, policy %+v, want put %v get %v read grace %v", c.limits.PendingTTL(), p, tt.put, tt.get, tt.read)
			}
		})
	}
	if _, err := DeploymentConfig(0, time.Hour); err == nil {
		t.Error("a zero file size was accepted")
	}
}
