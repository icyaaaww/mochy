package data

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
)

// Stored v1 format. A chunk is the store event {Type: chunk kind, Ver: 1}
// whose data is varint gen, round and a varint that is always 0 (the seq
// of the removed Pending log, kept so stored chunks still decode), the
// outcome as three length-prefixed strings, then the payload; a Round
// chunk has no payload and stores its After node there instead, a GenStart
// its Kept node. Payloads are JSON; each \u0000 escape in them is stored as
// U+FFFD, as the old jsonb columns were.
const codecVer = 1

var errCodec = errors.New("execution: corrupt stored entry")

func encodeChunk(c domain.Chunk) store.Event {
	b := binary.AppendVarint(nil, c.Gen)
	b = binary.AppendVarint(b, int64(c.Round))
	b = binary.AppendVarint(b, 0)
	for _, s := range []string{string(c.Outcome.Status), string(c.Outcome.FailureKind), c.Outcome.Reason} {
		b = appendString(b, s)
	}
	payload := c.Payload
	switch c.Kind {
	case domain.ChunkRound:
		payload = []byte(c.After)
	case domain.ChunkGenStart:
		payload = []byte(c.Kept)
	}
	return store.Event{Type: string(c.Kind), Ver: codecVer, Data: append(b, kernel.SanitizeJSON(payload)...)}
}

func eventsOf(cs []domain.Chunk) []store.Event {
	evs := make([]store.Event, len(cs))
	for i, c := range cs {
		evs[i] = encodeChunk(c)
	}
	return evs
}

func decodeChunk(r store.Record) (domain.Chunk, error) {
	if r.Ver != codecVer {
		return domain.Chunk{}, fmt.Errorf("%w: chunk %d version %d", errCodec, r.Seq, r.Ver)
	}
	c := domain.Chunk{Seq: int64(r.Seq), Kind: domain.ChunkKind(r.Type)}
	d := decoder{b: r.Data}
	c.Gen = d.varint()
	c.Round = int(d.varint())
	_ = d.varint()
	c.Outcome.Status = domain.Status(d.string())
	c.Outcome.FailureKind = runevent.FailureKind(d.string())
	c.Outcome.Reason = d.string()
	if d.bad {
		return domain.Chunk{}, fmt.Errorf("%w: chunk %d", errCodec, r.Seq)
	}
	switch {
	case c.Kind == domain.ChunkRound:
		c.After = kernel.NodeID(d.b)
	case c.Kind == domain.ChunkGenStart:
		c.Kept = kernel.NodeID(d.b)
	case len(d.b) > 0:
		c.Payload = append([]byte(nil), d.b...)
	}
	return c, nil
}

func appendString(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

// decoder reads what the encoders wrote; bad sticks on the first short read.
type decoder struct {
	b   []byte
	bad bool
}

func (d *decoder) varint() int64 {
	v, n := binary.Varint(d.b)
	if n <= 0 {
		d.bad = true
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *decoder) string() string {
	l, n := binary.Uvarint(d.b)
	if n <= 0 || uint64(len(d.b)-n) < l {
		d.bad = true
		return ""
	}
	s := string(d.b[n : n+int(l)])
	d.b = d.b[n+int(l):]
	return s
}

// checkSeqs requires cs to continue the log right after expected.
func checkSeqs(id kernel.ExecID, expected int64, cs []domain.Chunk) error {
	for i, c := range cs {
		if c.Seq != expected+1+int64(i) {
			return fmt.Errorf("%w: stream %s chunk seq %d at %d", store.ErrSeqConflict, id, c.Seq, expected+1+int64(i))
		}
	}
	return nil
}
