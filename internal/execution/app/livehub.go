package app

import (
	"sync"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// LiveWindow is the LiveHub's window, in chunks, per stream.
const LiveWindow = 1024

// LiveHub holds the latest chunks of every stream this process writes, so
// an in-process reader skips a batch period. The window keeps up to its
// size of chunks, and beyond that every chunk not yet durable and the
// durable tail's own chunk: a reader after the durable tail always reads
// on from here, whether the batcher flushes every period or only at the
// cut. A crash may reuse seqs of unflushed chunks; gen and the
// GenStart reset rule correct readers that saw them.
type LiveHub struct {
	cap int

	mu      sync.Mutex
	streams map[kernel.ExecID]*liveStream
	readers map[kernel.ExecID]map[chan struct{}]bool // Watch channels
}

type liveStream struct {
	window []domain.Chunk
	// durable is the highest seq known written to the store.
	durable int64
}

// NewLiveHub keeps window chunks per stream beyond the unflushed ones
// (default LiveWindow).
func NewLiveHub(window int) *LiveHub {
	if window <= 0 {
		window = LiveWindow
	}
	return &LiveHub{cap: window, streams: map[kernel.ExecID]*liveStream{},
		readers: map[kernel.ExecID]map[chan struct{}]bool{}}
}

// Watch returns a channel that is signalled after every Publish or Drop
// of exec from now on, whether or not the stream is held yet, and the
// func that stops it. A reader watches before it first looks, so a
// stream this process starts holding after the look still wakes it: the
// durable Hint of a GenStart can reach the reader before the commit's
// own Publish here. The signal holds one pending wake; a
// spurious one costs the reader one more look.
func (h *LiveHub) Watch(exec kernel.ExecID) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readers[exec] == nil {
		h.readers[exec] = map[chan struct{}]bool{}
	}
	h.readers[exec][ch] = true
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.readers[exec], ch)
		if len(h.readers[exec]) == 0 {
			delete(h.readers, exec)
		}
	}
}

// wake signals exec's watchers. Caller holds h.mu.
func (h *LiveHub) wake(exec kernel.ExecID) {
	for ch := range h.readers[exec] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Publish appends consecutive chunks of exec. Chunks that restart at or
// below the window's tail (a new gen after a zombie) replace it from there;
// a gap restarts the window.
func (h *LiveHub) Publish(exec kernel.ExecID, cs []domain.Chunk) {
	if len(cs) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.streams[exec]
	if st == nil {
		st = &liveStream{}
		h.streams[exec] = st
	}
	w := st.window
	for len(w) > 0 && w[len(w)-1].Seq >= cs[0].Seq {
		w = w[:len(w)-1]
	}
	if len(w) > 0 && w[len(w)-1].Seq+1 != cs[0].Seq {
		w = w[:0]
	}
	st.window = append(w, cs...)
	h.trim(st)
	h.wake(exec)
}

// Durable records that exec's chunks up to seq are written to the store,
// so the window may drop those before it. A stream not held here is left
// absent; a lower mark than one already recorded changes nothing.
func (h *LiveHub) Durable(exec kernel.ExecID, seq int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st := h.streams[exec]; st != nil && seq > st.durable {
		st.durable = seq
		h.trim(st)
	}
}

// trim drops the oldest chunks beyond the window's size that lie before
// the durable tail. Caller holds h.mu.
func (h *LiveHub) trim(st *liveStream) {
	w := st.window
	over := 0
	for over < len(w)-h.cap && w[over].Seq < st.durable {
		over++
	}
	if over > 0 {
		st.window = append([]domain.Chunk(nil), w[over:]...)
	}
}

// After returns the chunks right after cursor cur if the window holds cur
// itself (or starts at seq 1 for a zero cursor); nil for a stream not
// held here. Watch wakes a reader waiting for more.
func (h *LiveHub) After(exec kernel.ExecID, cur kernel.Cursor) []domain.Chunk {
	cs, _ := h.Within(exec, cur)
	return cs
}

// Within is After that also reports whether the window holds cur, so a
// reader at the window's tail knows the next chunk will be published here.
func (h *LiveHub) Within(exec kernel.ExecID, cur kernel.Cursor) ([]domain.Chunk, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.streams[exec]
	if st == nil {
		return nil, false
	}
	w := st.window
	if cur.Offset == 0 {
		if len(w) > 0 && w[0].Seq == 1 {
			return append([]domain.Chunk(nil), w...), true
		}
		return nil, false
	}
	for i, c := range w {
		if c.Seq == cur.Offset && c.Gen == cur.Gen {
			return append([]domain.Chunk(nil), w[i+1:]...), true
		}
	}
	return nil, false
}

// Drop forgets exec, waking its readers so they fall back to the durable
// log.
func (h *LiveHub) Drop(exec kernel.ExecID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.streams[exec]; ok {
		delete(h.streams, exec)
		h.wake(exec)
	}
}
