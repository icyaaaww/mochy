//go:build darwin || linux || windows

package hostexec

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/proto"
)

type getCapture struct {
	mu   sync.Mutex
	body map[string][]byte
	ends map[string]proto.End
	done map[string]chan struct{}
}

func newGetCapture() *getCapture {
	return &getCapture{
		body: map[string][]byte{},
		ends: map[string]proto.End{},
		done: map[string]chan struct{}{},
	}
}

func (c *getCapture) send(ch proto.Chunk) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.body[ch.ID] = append(c.body[ch.ID], ch.Data...)
	if ch.End != nil {
		c.ends[ch.ID] = *ch.End
		if chDone, ok := c.done[ch.ID]; ok {
			close(chDone)
		}
	}
}

func (c *getCapture) prepare(id string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan struct{})
	c.done[id] = ch
	return ch
}

// TestFSGetMidReadMutation exercises OpFSGet end-to-end through Call -> dispatch
// -> getFiles -> readLarge when a file grows, shrinks, or is overwritten after
// openRegular, verifying getFiles refuses the call with CodeConflict instead of
// returning torn bytes.
func TestFSGetMidReadMutation(t *testing.T) {
	cap := newGetCapture()
	x, err := New(Config{Dir: t.TempDir(), BootID: "boot"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	x.Attach(1, proto.Current, cap.send)

	root := t.TempDir()
	res, err := x.ensure(EnsureReq{Key: "w", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	w := World{Key: "w", Inc: res.Inc}

	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("stable"), 0o644); err != nil {
		t.Fatal(err)
	}

	callFSGet := func(t *testing.T, id string, paths []string) (proto.End, FSGetHead) {
		t.Helper()
		payload, err := json.Marshal(FSGetReq{World: w, Paths: paths})
		if err != nil {
			t.Fatal(err)
		}
		done := cap.prepare(id)
		x.Call(proto.Call{
			ID:        id,
			Kind:      OpFSGet,
			Payload:   payload,
			Epoch:     1,
			TimeoutMS: (20 * time.Second).Milliseconds(),
		})
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("fs.get %s timed out", id)
		}
		cap.mu.Lock()
		end := cap.ends[id]
		body := cap.body[id]
		cap.mu.Unlock()
		headBytes, _, _ := bytes.Cut(body, []byte{'\n'})
		var head FSGetHead
		if err := json.Unmarshal(headBytes, &head); err != nil {
			t.Fatalf("decode fs.get head %q: %v", body, err)
		}
		return end, head
	}

	for _, tc := range []struct {
		name   string
		paths  []string
		target string
		mutate func(full string) error
	}{
		{
			name:   "grow",
			paths:  []string{"mut-grow.txt"},
			target: "mut-grow.txt",
			mutate: func(p string) error { return os.WriteFile(p, []byte("0123456789-grown"), 0o644) },
		},
		{
			name:   "shrink",
			paths:  []string{"mut-shrink.txt"},
			target: "mut-shrink.txt",
			mutate: func(p string) error { return os.WriteFile(p, []byte("012"), 0o644) },
		},
		{
			name:   "overwrite",
			paths:  []string{"mut-overwrite.txt"},
			target: "mut-overwrite.txt",
			mutate: func(p string) error {
				if err := os.WriteFile(p, []byte("abcdefghij"), 0o644); err != nil {
					return err
				}
				future := time.Now().Add(2 * time.Second)
				return os.Chtimes(p, future, future)
			},
		},
		{
			name:   "second_file_mutated",
			paths:  []string{"ok.txt", "mut-second.txt"},
			target: "mut-second.txt",
			mutate: func(p string) error { return os.WriteFile(p, []byte("short"), 0o644) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := filepath.Join(root, tc.target)
			if err := os.WriteFile(full, []byte("0123456789"), 0o644); err != nil {
				t.Fatal(err)
			}
			var mutErr error
			mutated := false
			x.afterGetOpen = func(p string) {
				if p == tc.target {
					mutated = true
					mutErr = tc.mutate(full)
				}
			}
			t.Cleanup(func() { x.afterGetOpen = nil })

			end, head := callFSGet(t, "mid-"+tc.name, tc.paths)
			if !mutated {
				t.Fatalf("afterGetOpen hook did not fire for %q", tc.target)
			}
			if mutErr != nil {
				t.Fatalf("mutate %s: %v", tc.name, mutErr)
			}
			if end.Outcome != proto.OutcomeCompleted || head.Err == nil || head.Err.Code != CodeConflict {
				t.Fatalf("OpFSGet(%s) = end:%+v head:%+v, want %s", tc.name, end, head, CodeConflict)
			}
		})
	}
}
