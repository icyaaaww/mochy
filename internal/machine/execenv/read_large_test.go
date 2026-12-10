//go:build darwin || linux || windows

package execenv_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"iter"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	"github.com/mochyai/mochy/internal/machine/domain"
	machineenv "github.com/mochyai/mochy/internal/machine/execenv"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/transport/inproc"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// interceptMachines wraps a real machine Service so tests can count fs.read
// RPCs, inspect wire payloads, simulate an older daemon, or mutate a file
// between read calls.
type interceptMachines struct {
	m        machineenv.Machines
	onInvoke func(req app.InvokeRequest) (app.InvokeRequest, func())
	onReply  func(req app.InvokeRequest, body []byte) []byte
}

func (i *interceptMachines) GetStatus(ctx context.Context, o kernel.OwnerID, id kernel.MachineID) (domain.StatusView, error) {
	return i.m.GetStatus(ctx, o, id)
}

func (i *interceptMachines) Defer(ctx context.Context, o kernel.OwnerID, m kernel.MachineID, id domain.CallID, op domain.Op) error {
	return i.m.Defer(ctx, o, m, id, op)
}

func (i *interceptMachines) Invoke(ctx context.Context, req app.InvokeRequest) iter.Seq2[domain.BodyChunk, error] {
	var after func()
	if i.onInvoke != nil {
		req, after = i.onInvoke(req)
	}
	return func(yield func(domain.BodyChunk, error) bool) {
		if after != nil {
			defer after()
		}
		if i.onReply == nil {
			for ch, err := range i.m.Invoke(ctx, req) {
				if !yield(ch, err) {
					return
				}
			}
			return
		}
		var body []byte
		for ch, err := range i.m.Invoke(ctx, req) {
			if err != nil {
				yield(domain.BodyChunk{}, err)
				return
			}
			body = append(body, ch.Data...)
			if ch.End != nil {
				if ch.End.Kind == domain.OutcomeCompleted {
					body = i.onReply(req, body)
				}
				yield(domain.BodyChunk{Data: body, End: ch.End}, nil)
				return
			}
		}
	}
}

type readEnv struct {
	owner kernel.OwnerID
	id    kernel.MachineID
	root  string
	svcs  [2]*app.Service
}

func newReadEnv(t *testing.T, db store.DB) *readEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	owner := kernel.OwnerID("o-" + randHex(6))
	svcs := [2]*app.Service{newService(t, ctx, db), newService(t, ctx, db)}
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot-1", Shell: worldShell})
	if err != nil {
		t.Fatal(err)
	}
	link, err := inproc.Start(ctx, svcs[0], x, owner, domain.InstallID("i-"+randHex(6)), domain.Metadata{Hostname: "desk"})
	if err != nil {
		x.Close()
		cancel()
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "mount")
	mustMkdir(t, root)
	t.Cleanup(func() {
		if err := link.Close(context.Background()); err != nil {
			t.Error(err)
		}
		x.Close()
		cancel()
	})
	return &readEnv{owner: owner, id: link.Machine(), root: root, svcs: svcs}
}

func (e *readEnv) openWorld(t *testing.T, m machineenv.Machines) execenv.World {
	t.Helper()
	p := machineenv.New(m, clock{}, 0, 32<<20)
	ref, err := p.Ensure(t.Context(), machineenv.WorldKey(e.id, "m-"+randHex(4)), execenv.Spec{Owner: e.owner, Root: e.root})
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.Open(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func versionHex(b []byte) execenv.Version {
	sum := sha256.Sum256(b)
	return execenv.Version(hex.EncodeToString(sum[:16]))
}

// Large reads opt into 1 MiB chunks over both the local (in-memory) and
// remote (DB chunk log) routes, cutting a 5 MiB ReadFile from 41 fs.read
// RPCs down to 6 (5 x 1 MiB + EOF) while keeping small reads free of the
// opt-in field.
func TestReadFileLargeChunkCutsRPCs(t *testing.T) {
	const fileSize = 5 << 20
	data := make([]byte, fileSize)
	rng := rand.NewChaCha8([32]byte{1, 2, 3})
	rng.Read(data)

	matrix.Run(t, []store.Migrations{machinesql.Migrations()}, func(t *testing.T, db store.DB) {
		t.Run("routes", func(t *testing.T) {
			env := newReadEnv(t, db)
			if err := os.WriteFile(filepath.Join(env.root, "big.bin"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			countRows := func() int {
				t.Helper()
				var n int
				if err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
					return query.Of(s).QueryRow("SELECT count(*) FROM machine_calls").Scan(&n)
				}); err != nil {
					t.Fatal(err)
				}
				return n
			}

			for _, tc := range []struct {
				name string
				svc  *app.Service
			}{
				{"local", env.svcs[0]},
				{"remote", env.svcs[1]},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var mu sync.Mutex
					var readPayloads [][]byte
					wrapped := &interceptMachines{
						m: tc.svc,
						onInvoke: func(req app.InvokeRequest) (app.InvokeRequest, func()) {
							if req.Op.Kind == "fs.read" {
								mu.Lock()
								readPayloads = append(readPayloads, append([]byte(nil), req.Op.Payload...))
								mu.Unlock()
							}
							return req, nil
						},
					}
					w := env.openWorld(t, wrapped)
					tg, err := w.FS().Resolve(t.Context(), "big.bin")
					if err != nil {
						t.Fatal(err)
					}
					info, err := w.FS().Stat(t.Context(), tg)
					if err != nil {
						t.Fatal(err)
					}
					wantVer := info.Version
					if !strings.HasPrefix(string(wantVer), "m:") {
						t.Fatalf("Stat(5MiB) version = %q, want m:... metadata version", wantVer)
					}

					rowsBefore := countRows()
					got, ver, err := execenv.ReadFile(t.Context(), w.FS(), tg, 16<<20)
					if err != nil {
						t.Fatal(err)
					}
					rowsAdded := countRows() - rowsBefore

					if !bytes.Equal(got, data) || ver != wantVer {
						t.Fatalf("ReadFile got %d bytes version %q, want %d bytes version %q", len(got), ver, len(data), wantVer)
					}
					mu.Lock()
					nReads := len(readPayloads)
					mu.Unlock()
					// 5 x 1 MiB + empty EOF check = 6 RPCs (down from 41 at 128 KiB).
					if nReads != 6 || rowsAdded != 6 {
						t.Fatalf("fs.read RPCs = %d, machine_calls rows = %d, want 6", nReads, rowsAdded)
					}

					// A small read (<= 128 KiB) omits max_chunk on the wire.
					mu.Lock()
					readPayloads = nil
					mu.Unlock()
					small, sv, err := w.FS().Read(t.Context(), tg, 0, 64<<10)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(small, data[:64<<10]) || sv != wantVer {
						t.Fatalf("small read mismatch: %d bytes version %q", len(small), sv)
					}
					mu.Lock()
					var raw map[string]any
					if err := json.Unmarshal(readPayloads[0], &raw); err != nil {
						mu.Unlock()
						t.Fatal(err)
					}
					mu.Unlock()
					if _, has := raw["max_chunk"]; has {
						t.Fatalf("small read sent max_chunk: %v", raw)
					}
				})
			}
		})
	})
}

// A new server reading from an older daemon that ignores max_chunk (capping
// replies at 128 KiB) and returns legacy SHA-256 content hashes even for files
// over 256 KiB still reads the whole file cleanly.
func TestReadFileCompatWithOldDaemon(t *testing.T) {
	const fileSize = 512 << 10
	data := make([]byte, fileSize)
	rng := rand.NewChaCha8([32]byte{4, 5, 6})
	rng.Read(data)
	wantVer := versionHex(data)
	legacyVerJSON, err := json.Marshal(string(wantVer))
	if err != nil {
		t.Fatal(err)
	}

	matrix.Run(t, []store.Migrations{machinesql.Migrations()}, func(t *testing.T, db store.DB) {
		t.Run("old_daemon", func(t *testing.T) {
			env := newReadEnv(t, db)
			if err := os.WriteFile(filepath.Join(env.root, "compat.bin"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			reads := 0
			sawMaxChunk := false
			// Simulate an old daemon: strip max_chunk from fs.read requests so
			// replies cap at 128 KiB, and rewrite fs.stat/fs.read versions from
			// m:... back to the legacy SHA-256 content hash.
			wrapped := &interceptMachines{
				m: env.svcs[0],
				onInvoke: func(req app.InvokeRequest) (app.InvokeRequest, func()) {
					if req.Op.Kind != "fs.read" {
						return req, nil
					}
					var m map[string]any
					if err := json.Unmarshal(req.Op.Payload, &m); err != nil {
						t.Errorf("unmarshal fs.read: %v", err)
						return req, nil
					}
					mu.Lock()
					reads++
					if _, ok := m["max_chunk"]; ok {
						sawMaxChunk = true
					}
					mu.Unlock()
					delete(m, "max_chunk")
					stripped, err := json.Marshal(m)
					if err != nil {
						t.Errorf("marshal stripped fs.read: %v", err)
						return req, nil
					}
					req.Op.Payload = stripped
					return req, nil
				},
				onReply: func(req app.InvokeRequest, body []byte) []byte {
					if req.Op.Kind != "fs.stat" && req.Op.Kind != "fs.read" {
						return body
					}
					var rep struct {
						Result map[string]json.RawMessage `json:"result,omitempty"`
						Err    json.RawMessage            `json:"err,omitempty"`
					}
					if err := json.Unmarshal(body, &rep); err != nil {
						t.Errorf("unmarshal %s reply: %v", req.Op.Kind, err)
						return body
					}
					if rep.Err != nil || rep.Result == nil {
						return body
					}
					if _, ok := rep.Result["version"]; !ok {
						t.Errorf("%s reply missing version field", req.Op.Kind)
						return body
					}
					rep.Result["version"] = legacyVerJSON
					rewritten, err := json.Marshal(rep)
					if err != nil {
						t.Errorf("marshal rewritten %s reply: %v", req.Op.Kind, err)
						return body
					}
					return rewritten
				},
			}
			w := env.openWorld(t, wrapped)
			tg, err := w.FS().Resolve(t.Context(), "compat.bin")
			if err != nil {
				t.Fatal(err)
			}
			info, err := w.FS().Stat(t.Context(), tg)
			if err != nil {
				t.Fatal(err)
			}
			if info.Version != wantVer || strings.HasPrefix(string(info.Version), "m:") {
				t.Fatalf("Stat(512KiB) from old daemon = %q, want legacy SHA-256 %q", info.Version, wantVer)
			}
			got, ver, err := execenv.ReadFile(t.Context(), w.FS(), tg, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, data) || ver != wantVer {
				t.Fatalf("compat read got %d bytes version %q, want %d bytes version %q", len(got), ver, len(data), wantVer)
			}
			mu.Lock()
			defer mu.Unlock()
			if !sawMaxChunk {
				t.Fatal("new server did not send max_chunk for a large read")
			}
			// 4 x 128 KiB + 1 EOF = 5 RPCs against the simulated old daemon.
			if reads != 5 {
				t.Fatalf("compat fs.read RPCs = %d, want 5", reads)
			}
		})
	})
}

// Mid-read same-size overwrites trigger ErrVersionConflict on both version
// tiers: files up to 256 KiB hash the full content (detecting restored mtime
// on every OS), while larger files use stat metadata including ctime on Unix
// (detecting in-place same-size overwrites even when mtime is restored).
func TestReadFileDetectsMidReadSameSizeOverwrite(t *testing.T) {
	matrix.Run(t, []store.Migrations{machinesql.Migrations()}, func(t *testing.T, db store.DB) {
		t.Run("small_sha256_preserved_mtime", func(t *testing.T) {
			const fileSize = 256 << 10
			first := bytes.Repeat([]byte("A"), fileSize)
			second := bytes.Repeat([]byte("B"), fileSize)

			env := newReadEnv(t, db)
			full := filepath.Join(env.root, "small-race.bin")
			if err := os.WriteFile(full, first, 0o644); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(full)
			if err != nil {
				t.Fatal(err)
			}
			origMod := fi.ModTime()

			var mu sync.Mutex
			reads := 0
			// Strip max_chunk so the 256 KiB file takes 2 x 128 KiB chunks.
			wrapped := &interceptMachines{
				m: env.svcs[0],
				onInvoke: func(req app.InvokeRequest) (app.InvokeRequest, func()) {
					if req.Op.Kind != "fs.read" {
						return req, nil
					}
					var m map[string]any
					if err := json.Unmarshal(req.Op.Payload, &m); err != nil {
						t.Errorf("unmarshal fs.read: %v", err)
						return req, nil
					}
					delete(m, "max_chunk")
					if b, err := json.Marshal(m); err == nil {
						req.Op.Payload = b
					}
					mu.Lock()
					reads++
					n := reads
					mu.Unlock()
					if n != 1 {
						return req, nil
					}
					return req, func() {
						if err := os.WriteFile(full, second, 0o644); err != nil {
							t.Errorf("overwrite: %v", err)
						}
						if err := os.Chtimes(full, origMod, origMod); err != nil {
							t.Errorf("chtimes: %v", err)
						}
					}
				},
			}
			w := env.openWorld(t, wrapped)
			tg, err := w.FS().Resolve(t.Context(), "small-race.bin")
			if err != nil {
				t.Fatal(err)
			}
			info, err := w.FS().Stat(t.Context(), tg)
			if err != nil {
				t.Fatal(err)
			}
			if info.Version != versionHex(first) {
				t.Fatalf("Stat(256KiB) version = %q, want SHA-256 %q", info.Version, versionHex(first))
			}
			_, _, err = execenv.ReadFile(t.Context(), w.FS(), tg, 1<<20)
			if !errors.Is(err, execenv.ErrVersionConflict) {
				t.Fatalf("ReadFile err = %v, want ErrVersionConflict", err)
			}
		})

		t.Run("large_meta_conflict", func(t *testing.T) {
			const fileSize = 5 << 20
			first := bytes.Repeat([]byte("A"), fileSize)
			second := bytes.Repeat([]byte("B"), fileSize)

			env := newReadEnv(t, db)
			full := filepath.Join(env.root, "race.bin")
			if err := os.WriteFile(full, first, 0o644); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(full)
			if err != nil {
				t.Fatal(err)
			}
			origMod := fi.ModTime()

			var mu sync.Mutex
			reads := 0
			var w execenv.World
			var tg execenv.Target
			var origVer execenv.Version
			wrapped := &interceptMachines{
				m: env.svcs[0],
				onInvoke: func(req app.InvokeRequest) (app.InvokeRequest, func()) {
					if req.Op.Kind != "fs.read" {
						return req, nil
					}
					mu.Lock()
					reads++
					n := reads
					mu.Unlock()
					if n != 1 {
						return req, nil
					}
					return req, func() {
						if err := os.WriteFile(full, second, 0o644); err != nil {
							t.Errorf("overwrite: %v", err)
							return
						}
						if runtime.GOOS == "windows" {
							// Windows metadata version tracks size+mtime; advance
							// mtime deterministically so coarse clocks cannot tie.
							bumped := origMod.Add(time.Second)
							if err := os.Chtimes(full, bumped, bumped); err != nil {
								t.Errorf("chtimes: %v", err)
							}
							return
						}
						// On Unix, restore mtime so detection proves ctime changed.
						// Wait for the kernel clock tick if coarse timestamps tied.
						deadline := time.Now().Add(500 * time.Millisecond)
						for {
							if err := os.Chtimes(full, origMod, origMod); err != nil {
								t.Errorf("chtimes: %v", err)
								return
							}
							st, err := w.FS().Stat(t.Context(), tg)
							if err != nil || st.Version != origVer || time.Now().After(deadline) {
								return
							}
							runtime.Gosched()
						}
					}
				},
			}
			w = env.openWorld(t, wrapped)
			tg, err = w.FS().Resolve(t.Context(), "race.bin")
			if err != nil {
				t.Fatal(err)
			}
			info, err := w.FS().Stat(t.Context(), tg)
			if err != nil {
				t.Fatal(err)
			}
			origVer = info.Version
			if !strings.HasPrefix(string(origVer), "m:") {
				t.Fatalf("Stat(5MiB) version = %q, want m:... metadata version", origVer)
			}
			_, _, err = execenv.ReadFile(t.Context(), w.FS(), tg, 16<<20)
			if !errors.Is(err, execenv.ErrVersionConflict) {
				t.Fatalf("ReadFile err = %v, want ErrVersionConflict", err)
			}
		})
	})
}

// machine/execenv's defaultReadChunk and maxReadChunk stay in step with
// hostexec's default and opt-in large read caps: if either side drifts, the
// daemon's clamping reveals the mismatch.
func TestReadChunkLimitsMatchDaemon(t *testing.T) {
	const fileSize = 2 << 20
	data := bytes.Repeat([]byte("abcd"), fileSize/4)

	matrix.Run(t, []store.Migrations{machinesql.Migrations()}, func(t *testing.T, db store.DB) {
		t.Run("limits", func(t *testing.T) {
			env := newReadEnv(t, db)
			if err := os.WriteFile(filepath.Join(env.root, "limits.bin"), data, 0o644); err != nil {
				t.Fatal(err)
			}

			var mu sync.Mutex
			var rewrite func(m map[string]any)
			var lastPayload map[string]any
			wrapped := &interceptMachines{
				m: env.svcs[0],
				onInvoke: func(req app.InvokeRequest) (app.InvokeRequest, func()) {
					if req.Op.Kind != "fs.read" {
						return req, nil
					}
					var m map[string]any
					if err := json.Unmarshal(req.Op.Payload, &m); err != nil {
						t.Errorf("unmarshal fs.read: %v", err)
						return req, nil
					}
					mu.Lock()
					lastPayload = m
					fn := rewrite
					mu.Unlock()
					if fn != nil {
						cloned := make(map[string]any, len(m))
						for k, v := range m {
							cloned[k] = v
						}
						fn(cloned)
						b, err := json.Marshal(cloned)
						if err != nil {
							t.Errorf("marshal rewritten fs.read: %v", err)
							return req, nil
						}
						req.Op.Payload = b
					}
					return req, nil
				},
			}
			w := env.openWorld(t, wrapped)
			tg, err := w.FS().Resolve(t.Context(), "limits.bin")
			if err != nil {
				t.Fatal(err)
			}

			// At DefaultReadChunk, execenv omits max_chunk and gets a full default chunk.
			got, _, err := w.FS().Read(t.Context(), tg, 0, machineenv.DefaultReadChunk)
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			_, sentAtDefault := lastPayload["max_chunk"]
			mu.Unlock()
			if len(got) != machineenv.DefaultReadChunk || sentAtDefault {
				t.Fatalf("at DefaultReadChunk: got %d bytes sentMaxChunk=%v, want %d bytes without max_chunk",
					len(got), sentAtDefault, machineenv.DefaultReadChunk)
			}

			// Without max_chunk on a large request, hostexec caps at its default limit: must equal DefaultReadChunk.
			mu.Lock()
			rewrite = func(m map[string]any) { delete(m, "max_chunk") }
			mu.Unlock()
			got, _, err = w.FS().Read(t.Context(), tg, 0, fileSize)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != machineenv.DefaultReadChunk {
				t.Fatalf("hostexec default read cap = %d, want execenv.DefaultReadChunk (%d)", len(got), machineenv.DefaultReadChunk)
			}

			// Normal large read sends max_chunk == MaxReadChunk and gets MaxReadChunk bytes back.
			mu.Lock()
			rewrite = nil
			mu.Unlock()
			got, _, err = w.FS().Read(t.Context(), tg, 0, fileSize)
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			sentMaxChunk, _ := lastPayload["max_chunk"].(float64)
			mu.Unlock()
			if int64(sentMaxChunk) != machineenv.MaxReadChunk || len(got) != machineenv.MaxReadChunk {
				t.Fatalf("large read sent max_chunk=%v got %d bytes, want %d",
					sentMaxChunk, len(got), machineenv.MaxReadChunk)
			}

			// Requesting above MaxReadChunk makes hostexec clamp at its maxLargeRead: must equal MaxReadChunk.
			mu.Lock()
			rewrite = func(m map[string]any) { m["max_chunk"] = 32 << 20 }
			mu.Unlock()
			got, _, err = w.FS().Read(t.Context(), tg, 0, fileSize)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != machineenv.MaxReadChunk {
				t.Fatalf("hostexec large read cap = %d, want execenv.MaxReadChunk (%d)", len(got), machineenv.MaxReadChunk)
			}
		})
	})
}
