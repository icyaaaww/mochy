package load

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// profiling is set by DIFFTEST_PPROF=1: the new server then runs with --pprof-addr and
// each run saves CPU, goroutine, block and mutex profiles in its dir.
func profiling() bool { return os.Getenv("DIFFTEST_PPROF") == "1" }

// profileSeconds is the CPU profile length, taken from the start of the
// measured phase (DIFFTEST_PPROF_SECONDS, default 5).
func profileSeconds() int {
	if n, err := strconv.Atoi(os.Getenv("DIFFTEST_PPROF_SECONDS")); err == nil && n > 0 {
		return n
	}
	return 5
}

// profiler collects the profiles of one measured phase.
type profiler struct {
	base string // http://addr
	dir  string
	wg   sync.WaitGroup
	mu   sync.Mutex
	errs []error
}

func startProfiles(p *proc) *profiler {
	if p.pprof == "" {
		return nil
	}
	pr := &profiler{base: "http://" + p.pprof, dir: filepath.Dir(p.log)}
	secs := profileSeconds()
	pr.fetch("cpu.pprof", "/debug/pprof/profile?seconds="+strconv.Itoa(secs), time.Duration(secs+30)*time.Second)
	pr.wg.Go(func() {
		time.Sleep(time.Duration(secs) * time.Second / 2)
		pr.get("goroutine.txt", "/debug/pprof/goroutine?debug=1", 30*time.Second)
	})
	return pr
}

// finish saves the cumulative block and mutex profiles and Prometheus metrics
// and waits for the CPU profile; errors only go to the log.
func (pr *profiler) finish(log func(string, ...any)) {
	if pr == nil {
		return
	}
	pr.wg.Wait()
	pr.get("block.pprof", "/debug/pprof/block", 30*time.Second)
	pr.get("mutex.pprof", "/debug/pprof/mutex", 30*time.Second)
	pr.get("metrics.prom", "/metrics", 30*time.Second)
	for _, err := range pr.errs {
		log("pprof: %v", err)
	}
}

func (pr *profiler) fetch(name, path string, timeout time.Duration) {
	pr.wg.Go(func() { pr.get(name, path, timeout) })
}

func (pr *profiler) get(name, path string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, pr.base+path, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: status %d", path, resp.StatusCode)
		}
		f, err := os.Create(filepath.Join(pr.dir, name))
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(f, resp.Body)
		return err
	}()
	if err != nil {
		pr.mu.Lock()
		pr.errs = append(pr.errs, err)
		pr.mu.Unlock()
	}
}
