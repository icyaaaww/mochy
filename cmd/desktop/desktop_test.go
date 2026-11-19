//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

func boot(t *testing.T, dir string) (*desktop, *app.Running, error) {
	t.Helper()
	d, err := newDesktop(testConfig(dir))
	if err != nil {
		t.Fatalf("newDesktop: %v", err)
	}
	r, err := d.boot.Run(t.Context(), d.in)
	return d, r, err
}

func ignoreOpen(app.OpenWindow) error { return nil }

// testConfig has no probe delay: the drain after a cancel would otherwise
// idle the full wall-clock delay, which no test here asserts on.
func testConfig(dir string) config {
	tm := domain.DefaultTimings()
	tm.DrainProbeDelay = 0
	return config{StateDir: dir, Listen: "127.0.0.1:0", Timings: tm}
}

func drain(t *testing.T, d *desktop) {
	t.Helper()
	// A cancelled ctx skips the probe delay; releasing still gets the grace.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.drain.Run(ctx); err != nil {
		t.Errorf("Drain: %v", err)
	}
}

func readyz(t *testing.T, addr string) int {
	t.Helper()
	resp, err := testClient.Get("http://" + addr + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz: %v", err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func machines(t *testing.T, db store.DB) []string {
	t.Helper()
	var ids []string
	err := db.Read(t.Context(), func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		rows, err := q.Query(`SELECT id FROM machine_machines ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("list machines: %v", err)
	}
	return ids
}

func TestDesktopLifecycle(t *testing.T) {
	dir := t.TempDir()
	d, r, err := boot(t, dir)
	if err != nil {
		t.Fatalf("Boot: %v", err)
	}
	if code := readyz(t, r.RT.Addr()); code != http.StatusOK {
		t.Errorf("/readyz = %d, want 200", code)
	}
	first := machines(t, r.DB)
	if len(first) != 1 {
		t.Fatalf("machines = %v, want the local machine only", first)
	}

	if _, _, err := boot(t, dir); !errors.Is(err, store.ErrLocked) {
		t.Errorf("second Boot: %v, want ErrLocked", err)
	}
	if err := run(t.Context(), testConfig(dir), nil, ignoreOpen); !errors.Is(err, store.ErrLocked) {
		t.Errorf("second run: %v, want ErrLocked", err)
	}

	drain(t, d)
	d, r, err = boot(t, dir)
	if err != nil {
		t.Fatalf("Boot after drain: %v", err)
	}
	defer drain(t, d)
	if again := machines(t, r.DB); len(again) != 1 || again[0] != first[0] {
		t.Errorf("machines after restart = %v, want %v", again, first)
	}
}

func TestRunServesUntilCancelled(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	cfg := servingConfig(t, dir)
	go func() { done <- run(ctx, cfg, nil, ignoreOpen) }()

	waitServing(t, cfg.Listen, done)
	if _, err := os.Stat(filepath.Join(dir, "instance.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("instance.json: %v; nothing should write the launch token to disk", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run: %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("run did not return after cancel")
	}
}

// servingConfig is testConfig on a loopback port picked up front, so the
// test knows where run listens.
func servingConfig(t *testing.T, dir string) config {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(dir)
	cfg.Listen = l.Addr().String()
	l.Close()
	return cfg
}

// waitServing polls addr's /readyz until it answers 200.
func waitServing(t *testing.T, addr string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("run returned before serving: %v", err)
		default:
		}
		if resp, err := testClient.Get("http://" + addr + "/readyz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("run never became ready")
}
