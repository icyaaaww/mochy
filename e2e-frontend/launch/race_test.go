package launch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A report runs from its mark to the closing rule; text around it, other
// reports and a report cut off by the process dying are each told apart.
func TestRacesInSplitsReports(t *testing.T) {
	text := strings.Join([]string{
		"time=x level=INFO msg=started",
		"==================",
		"WARNING: DATA RACE",
		"Write at 0x1 by goroutine 7:",
		"  main.f()",
		"==================",
		"time=x level=INFO msg=between",
		"==================",
		"WARNING: DATA RACE",
		"Read at 0x2 by goroutine 8:",
		"==================",
		"Found 2 data race(s)",
		"==================",
		"WARNING: DATA RACE",
		"Write at 0x3 by goroutine 9:",
	}, "\n")
	got := racesIn(text)
	if len(got) != 3 {
		t.Fatalf("%d reports, want 3: %q", len(got), got)
	}
	if want := "WARNING: DATA RACE\nWrite at 0x1 by goroutine 7:\n  main.f()"; got[0] != want {
		t.Errorf("first report %q, want %q", got[0], want)
	}
	if !strings.HasPrefix(got[2], "WARNING: DATA RACE\nWrite at 0x3") {
		t.Errorf("a report cut off by the process dying: %q", got[2])
	}
	if got := racesIn("time=x level=WARN msg=\"a data race in my words\"\n"); len(got) != 0 {
		t.Errorf("a log line is not a report: %q", got)
	}
}

// One report is bounded: a race with deep stacks does not fill the report.
func TestRacesInBoundsAReport(t *testing.T) {
	lines := []string{"WARNING: DATA RACE"}
	for range 500 {
		lines = append(lines, "  frame")
	}
	lines = append(lines, "==================")
	got := racesIn(strings.Join(lines, "\n"))
	if len(got) != 1 || strings.Count(got[0], "\n")+1 != maxRaceLines {
		t.Fatalf("%d reports, first of %d lines, want 1 of %d", len(got), strings.Count(got[0], "\n")+1, maxRaceLines)
	}
}

// buildAndRun compiles src as a main package with the server's build
// command, runs it with stdout and stderr in a log and returns that log.
func buildAndRun(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "probe")
	if err := goBuildRace(context.Background(), dir, ".", bin); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "probe.log")
	f, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command(bin)
	cmd.Stdout, cmd.Stderr = f, f
	_ = cmd.Run() // the race runtime ends a racing process with status 66
	return log
}

const racyMain = `package main

import "sync"

var n int

func main() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 1000 {
			n++
		}
	}()
	for range 1000 {
		n++
	}
	wg.Wait()
}
`

const cleanMain = `package main

import "sync"

var (
	mu sync.Mutex
	n  int
)

func main() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 1000 {
			mu.Lock()
			n++
			mu.Unlock()
		}
	}()
	for range 1000 {
		mu.Lock()
		n++
		mu.Unlock()
	}
	wg.Wait()
}
`

// The server build is a race build, and RaceReports reads what the race
// runtime writes: a program that races yields a report, one that does not
// yields none. Without -race in the build the racy program prints nothing.
func TestServerBuildReportsARaceInItsLog(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles two programs with the race runtime")
	}
	got, err := RaceReports(map[string]string{"racy": buildAndRun(t, racyMain), "clean": buildAndRun(t, cleanMain)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got["racy"]) == 0 || !strings.HasPrefix(got["racy"][0], raceMark) {
		t.Errorf("racy program: reports %q, want one from %q", got["racy"], raceMark)
	}
	if len(got["clean"]) != 0 {
		t.Errorf("race-free program: reports %q", got["clean"])
	}
}

func TestRaceReportsReadsEveryLog(t *testing.T) {
	if _, err := RaceReports(map[string]string{"i1": filepath.Join(t.TempDir(), "missing.log")}); err == nil {
		t.Error("a log that cannot be read is an error, not a clean log")
	}
}
