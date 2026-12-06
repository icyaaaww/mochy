//go:build darwin || linux || windows

package hostexec

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

func TestOutputCursorSurvivesSeal(t *testing.T) {
	for _, tc := range []struct {
		name           string
		tailBeforeSeal bool
		want           string
	}{
		{"tail before cutoff", true, "1\n2\n3\n4\n5\n"},
		{"tail between cutoff and publication", false, "1\n2\n3\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				x, err := New(Config{Dir: t.TempDir(), BootID: "boot"})
				if err != nil {
					t.Fatal(err)
				}
				defer x.Close()
				world, err := x.ensure(EnsureReq{Key: "w", Root: t.TempDir()})
				if err != nil {
					t.Fatal(err)
				}
				rec := x.recDir(worldRec{Key: "w"}, "k")
				if err := os.Mkdir(rec, 0700); err != nil {
					t.Fatal(err)
				}
				// A restarted reader recognizes a live shim by its PID and start time.
				start, ok := procStart(os.Getpid())
				if !ok {
					t.Fatal("missing shim start time")
				}
				if err := writeJSON(filepath.Join(rec, "meta.json"), meta{Boot: "boot", Shim: os.Getpid(), ShimStart: start}); err != nil {
					t.Fatal(err)
				}
				dst, err := createOut(filepath.Join(rec, "out"))
				if err != nil {
					t.Fatal(err)
				}
				r, w := io.Pipe()
				defer w.Close()
				out := copyOutput(newSegWriter(rec, 0, dst), r)
				send := func(data string) {
					t.Helper()
					if _, err := io.WriteString(w, data); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
				}
				send("1\n2\n3\n")
				if tc.tailBeforeSeal {
					send("4\n5\n")
				}
				// Keep the pipe open across the grace period, as a descendant can.
				size, err := out.finalSize(rec)
				if err != nil {
					t.Fatal(err)
				}
				if !tc.tailBeforeSeal {
					send("4\n5\n")
				}
				req := ProcReadReq{World: World{Key: "w", Inc: world.Inc}, Key: "k", Max: 32}
				live, err := x.read(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(rec, "exit.json"), exitRec{Exit: Exit{Code: 7}, Size: size}); err != nil {
					t.Fatal(err)
				}
				req.Off = live.Next
				end, err := x.read(t.Context(), req)
				if err != nil {
					t.Fatalf("live read %q, next %d, sealed size %d: %v", live.Data, live.Next, size, err)
				}
				if string(live.Data) != tc.want || live.Exit != nil || live.Next != int64(len(tc.want)) || size != live.Next || end.Next != live.Next || len(end.Data) != 0 || end.Exit == nil || *end.Exit != (Exit{Code: 7}) {
					t.Fatalf("live %+v, end %+v, sealed size %d, want %q followed by exit 7", live, end, size, tc.want)
				}
			})
		})
	}
}
