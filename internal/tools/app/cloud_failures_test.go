//go:build darwin || linux

package app_test

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// wantPanicResult: a panic in world or space code on a goroutine the
// transfer started ends the call with an error result and is logged with
// its stack, and the test process lives on. Goroutines already running may
// panic too, so there may be more than one.
func wantPanicResult(t *testing.T, o toolrt.Outcome, logs *testkit.Logs) {
	t.Helper()
	if !o.IsError || !strings.Contains(text(o), "panic") {
		t.Fatalf("result = %+v, want an error result naming the panic", o)
	}
	if got := logs.String(); !strings.Contains(got, "tools: goroutine panic") || !strings.Contains(got, "stack=") {
		t.Fatalf("log = %q, want the panic logged with its stack", got)
	}
}

// The world's Extract runs on its own goroutine beside the tar writer.
func TestStreamPullExtractPanicFailsTheCall(t *testing.T) {
	logs := testkit.CaptureLogs(t)
	space := newMemSpace()
	space.seed("a.txt", "a")
	space.seed("b.txt", "b")
	w := panicMemWorld{fs: panicTreesFS{treesFS: treesFS{newMemFS(true, nil)}}}
	o := runCloud(t, cloudCatalog(t, space, 1<<20, false), domain.ToolCloudPull, `{}`, w, nil)
	wantPanicResult(t, o, logs)
}

// Uploads run on goroutines on every push path: the tar stream's, the
// per-file batch reads', and the small files a BatchReader read at once.
func TestPushUploadPanicFailsTheCall(t *testing.T) {
	for name, w := range map[string]execenv.World{
		"stream":       memWorld{newMemFS(true, bigTree(5))},
		"batch":        memWorld{newMemFS(false, bigTree(5))},
		"batch reader": batchReaderWorld{newBatchReaderFS(bigTree(5))},
	} {
		t.Run(name, func(t *testing.T) {
			logs := testkit.CaptureLogs(t)
			space := newMemSpace()
			space.beforePut = func() { panic("boom in put") }
			o := runCloud(t, cloudCatalog(t, space, 1<<20, false), domain.ToolCloudPush, `{"path":"/root/proj","dest":"proj"}`, w, nil)
			wantPanicResult(t, o, logs)
		})
	}
}

// A hard link's copy is read back from the space on its own goroutine.
func TestStreamPushLinkReadPanicFailsTheCall(t *testing.T) {
	logs := testkit.CaptureLogs(t)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeEntry(tw, "proj/a.txt", []byte("shared"))
	if err := tw.WriteHeader(&tar.Header{Name: "proj/b.txt", Typeflag: tar.TypeLink, Linkname: "proj/a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	f := newMemFS(true, map[string]string{"/root/proj/a.txt": "shared"})
	f.rawArchive = buf.Bytes()
	space := newMemSpace()
	space.read = func(context.Context) error { panic("boom in link read") }
	o := runCloud(t, cloudCatalog(t, space, 1<<20, false), domain.ToolCloudPush, `{"path":"/root/proj","dest":"proj"}`, memWorld{f}, nil)
	wantPanicResult(t, o, logs)
}

// Each batch runs on its own goroutine, the world's batch read included.
func TestBatchPanicFailsTheCall(t *testing.T) {
	logs := testkit.CaptureLogs(t)
	fs := newBatchReaderFS(bigTree(5))
	fs.onBatch = func(context.Context, []execenv.Target) ([][]byte, error) { panic("boom in batch read") }
	o := runCloud(t, cloudCatalog(t, newMemSpace(), 1<<20, false), domain.ToolCloudPush, `{"path":"/root/proj","dest":"proj"}`,
		batchReaderWorld{fs}, nil)
	wantPanicResult(t, o, logs)
}

// A reader that panics stops the reads beside it: the call ends with the
// panic at once, not when its deadline passes.
func TestPullReaderPanicStopsOtherReads(t *testing.T) {
	for name, trees := range paths {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				logs := testkit.CaptureLogs(t)
				space := newMemSpace()
				space.seed("a.txt", "a")
				space.seed("b.txt", "b")
				var reads atomic.Int32
				started := make(chan struct{})
				space.read = func(ctx context.Context) error {
					if reads.Add(1) == 1 {
						<-started
						panic("boom in read")
					}
					close(started)
					<-ctx.Done()
					return ctx.Err()
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				start := time.Now()
				o, err := cloudCatalog(t, space, 1<<20, false).Execute(ctx,
					cloudCall(domain.ToolCloudPull, `{}`, memWorld{newMemFS(trees, nil)}, nil, nil))
				if err != nil || time.Since(start) != 0 {
					t.Fatalf("err = %v after %v, want the panic at once", err, time.Since(start))
				}
				wantPanicResult(t, o, logs)
			})
		})
	}
}

// cancelledExtractFS reports a stream cut short as its context's end, as
// an extraction bound to the context (a request to a container) does.
type cancelledExtractFS struct{ treesFS }

func (f cancelledExtractFS) Extract(ctx context.Context, t execenv.Target, r io.Reader) error {
	if err := f.treesFS.Extract(ctx, t, r); err != nil {
		return cmp.Or(ctx.Err(), err)
	}
	return nil
}

// fsWorld is a memWorld whose FS is fs.
type fsWorld struct {
	memWorld
	fs execenv.FS
}

func (w fsWorld) FS() execenv.FS { return w.fs }

// A lone file streams straight from the space into the archive. One that
// cannot be opened is skipped and logged; one whose read fails
// midway fails the pull, which names the file and why, not the extraction
// it cut short.
func TestStreamPullDirectReadFailures(t *testing.T) {
	t.Run("open", func(t *testing.T) {
		logs := testkit.CaptureLogs(t)
		space := newMemSpace()
		space.seed("a.txt", "aaa")
		space.getErr["a.txt"] = errUnavailable
		o := runCloud(t, cloudCatalog(t, space, 1<<20, false), domain.ToolCloudPull, `{}`, memWorld{newMemFS(true, nil)}, nil)
		out := decodeOut[app.PullOutput](t, o)
		if out.Errors != 1 || !o.Failed {
			t.Fatalf("out = %+v failed %v", out, o.Failed)
		}
		if got := logs.String(); strings.Count(got, "tools: cloud_pull skipped a file") != 1 || !strings.Contains(got, "path=a.txt") {
			t.Fatalf("log = %q, want the skipped file", got)
		}
	})
	t.Run("midway", func(t *testing.T) {
		space := newMemSpace()
		space.seed("a.txt", "aaa")
		space.bodyErr = map[string]error{"a.txt": errUnavailable}
		f := newMemFS(true, nil)
		o := runCloud(t, cloudCatalog(t, space, 1<<20, false), domain.ToolCloudPull, `{}`,
			fsWorld{memWorld{f}, cancelledExtractFS{treesFS{f}}}, nil)
		if !o.IsError || !strings.Contains(text(o), "a.txt: 503") {
			t.Fatalf("result = %q, want the failed file and why", text(o))
		}
	})
}
