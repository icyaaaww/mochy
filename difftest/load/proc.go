package load

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Usage is a process's resource use from getrusage.
type Usage struct {
	CPU     time.Duration // user + system
	PeakRSS int64         // bytes
}

// proc is one server under load.
type proc struct {
	api   string // the /api root
	token string // the new server's launch token; empty for the old system
	cmd   *exec.Cmd
	done  chan struct{}
	log   string
	pprof string // the new server's pprof listener when profiling; empty otherwise
}

func (p *proc) auth(req *http.Request) {
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
}

// start runs cmd in its own process group with stdout and stderr in log.
// When announce is set it reads stdout through it until it returns true.
func start(cmd *exec.Cmd, log string, announce func(line string) bool) (*proc, error) {
	f, err := os.Create(log)
	if err != nil {
		return nil, err
	}
	cmd.Stderr = f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out io.ReadCloser
	if announce == nil {
		cmd.Stdout = f
	} else if out, err = cmd.StdoutPipe(); err != nil {
		f.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		f.Close()
		return nil, err
	}
	p := &proc{cmd: cmd, done: make(chan struct{}), log: log}
	read := make(chan struct{})
	if out != nil {
		go func() { copyAnnounced(out, f, announce); close(read) }()
	} else {
		close(read)
	}
	// Wait closes the pipe, so it runs only after the reads are done.
	go func() { <-read; _ = cmd.Wait(); f.Close(); close(p.done) }()
	return p, nil
}

// ready polls GET /api/health until 200.
func (p *proc) ready(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodGet, p.api+"/health", nil)
		p.auth(req)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-p.done:
			return fmt.Errorf("load: server exited during start, log %s", p.log)
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("load: server not healthy after %s, log %s", timeout, p.log)
}

// stop sends SIGTERM, then SIGKILL after grace, and returns the usage of
// the whole life of the process.
func (p *proc) stop(grace time.Duration) (Usage, error) {
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(grace):
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.done
	}
	return usageOf(p.cmd.ProcessState)
}

// errNoUsage means the platform's rusage could not be read.
var errNoUsage = errors.New("load: no rusage")

func usageOf(ps *os.ProcessState) (Usage, error) {
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok {
		return Usage{}, errNoUsage
	}
	rss := ru.Maxrss
	if runtime.GOOS != "darwin" {
		rss *= 1024 // Linux reports KiB, macOS bytes
	}
	return Usage{CPU: ps.UserTime() + ps.SystemTime(), PeakRSS: rss}, nil
}

// copyAnnounced hands stdout lines to announce until it returns true and
// copies every other line to w.
func copyAnnounced(r io.Reader, w io.Writer, announce func(string) bool) {
	sc := bufio.NewScanner(r)
	announced := false
	for sc.Scan() {
		if !announced && announce(sc.Text()) {
			announced = true
			continue
		}
		fmt.Fprintln(w, sc.Text())
	}
}

// cpuNow is the CPU time pid has used so far, from ps(1), whose TIME is
// [[dd-]hh:]mm:ss.cc.
func cpuNow(pid int) (time.Duration, error) {
	out, err := exec.Command("ps", "-o", "time=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, fmt.Errorf("load: ps %d: %w", pid, err)
	}
	return parseCPU(strings.TrimSpace(string(out)))
}

func parseCPU(s string) (time.Duration, error) {
	var days time.Duration
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0, fmt.Errorf("load: cpu time %q: %w", s, err)
		}
		days, s = time.Duration(n)*24*time.Hour, rest
	}
	parts := strings.Split(s, ":")
	sec, err := strconv.ParseFloat(parts[len(parts)-1], 64)
	if err != nil || len(parts) > 3 {
		return 0, fmt.Errorf("load: cpu time %q", s)
	}
	total := days + time.Duration(sec*float64(time.Second))
	unit := time.Minute
	for i := len(parts) - 2; i >= 0; i-- {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return 0, fmt.Errorf("load: cpu time %q: %w", s, err)
		}
		total += time.Duration(n) * unit
		unit *= 60
	}
	return total, nil
}
