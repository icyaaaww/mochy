package pprof_test

import (
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/obs"
	obspprof "github.com/mochyai/mochy/internal/obs/pprof"
)

func TestCheckLoopbackAddrAndPprofServer(t *testing.T) {
	for _, okAddr := range []string{"", "localhost:6060", "LOCALHOST:6060", "127.0.0.1:0", "127.0.1.2:6060", "[::1]:6060"} {
		if err := obspprof.CheckLoopbackAddr(okAddr); err != nil {
			t.Errorf("CheckLoopbackAddr(%q) = %v, want nil", okAddr, err)
		}
	}
	for _, badAddr := range []string{":6060", "0.0.0.0:6060", "[::]:6060", "192.168.1.10:6060", "example.com:6060", "localhost:", "not-host-port"} {
		if err := obspprof.CheckLoopbackAddr(badAddr); !errors.Is(err, obspprof.ErrNotLoopback) {
			t.Errorf("CheckLoopbackAddr(%q) = %v, want ErrNotLoopback", badAddr, err)
		}
	}
	if srv, err := obspprof.Start(""); err != nil || srv != nil {
		t.Fatalf("Start empty = (%v, %v), want (nil, nil)", srv, err)
	}
	if _, err := obspprof.Start("0.0.0.0:0"); !errors.Is(err, obspprof.ErrNotLoopback) {
		t.Fatalf("Start wildcard err = %v, want ErrNotLoopback", err)
	}

	var nilSrv *obspprof.Server
	if nilSrv.Addr() != "" || nilSrv.Close() != nil {
		t.Fatal("nil Server methods not safe")
	}
	nilSrv.SetMetrics(nil)

	srv, err := obspprof.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Close() }()

	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 5 * time.Second}
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return resp.StatusCode, string(body)
	}

	if code, body := get("/debug/pprof/goroutine?debug=1"); code != http.StatusOK || !strings.Contains(body, "goroutine profile") {
		t.Fatalf("pprof goroutine = %d, len=%d", code, len(body))
	}
	if code, _ := get("/debug/pprof/cmdline"); code != http.StatusNotFound {
		t.Fatalf("pprof cmdline status = %d, want 404", code)
	}
	if code, _ := get("/metrics"); code != http.StatusNotFound {
		t.Fatalf("unset /metrics status = %d, want 404", code)
	}

	m := obs.NewMetrics(obs.Config{Version: "test", Form: "server", Engine: "sqlite"})
	srv.SetMetrics(m.Handler())
	if code, body := get("/metrics"); code != http.StatusOK || !strings.Contains(body, `mochy_build_info{version="test",form="server",engine="sqlite"} 1`) {
		t.Fatalf("installed /metrics = %d, body=%q", code, body)
	}
	srv.SetMetrics(nil)
	if code, _ := get("/metrics"); code != http.StatusNotFound {
		t.Fatalf("cleared /metrics status = %d, want 404", code)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := runtime.SetMutexProfileFraction(-1); got != 0 {
		t.Fatalf("mutex profile fraction after Close = %d, want 0", got)
	}
}
