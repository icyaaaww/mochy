package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// Body size limits. A chunk over MaxChunkBytes is rejected; a body that
// would pass MaxBodyBytes ends with End(truncated) instead.
const (
	MaxChunkBytes = 256 << 10
	MaxBodyBytes  = 64 << 20
)

// BodyChunk is one CallBody log entry. Seq is the log seq (from 1) when
// stored, and the daemon seq when delivered from memory.
type BodyChunk struct {
	Seq  kernel.Seq
	Data []byte
	// End is set on the last chunk only.
	End *Outcome
}

// AppendChunks checks chunks against the call's body and records them. The
// returned slice is what to store: when the size limit is reached it ends
// with End(truncated) and the rest is dropped.
func AppendChunks(c *Call, expectedSeq kernel.Seq, chunks []BodyChunk) ([]BodyChunk, error) {
	if c.bodyEnded {
		return nil, ErrBodyEnded
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("%w: empty append", ErrInvalid)
	}
	out := make([]BodyChunk, 0, len(chunks))
	total := c.bodyBytes
	for i, ch := range chunks {
		if ch.Seq != expectedSeq+kernel.Seq(i)+1 {
			return nil, fmt.Errorf("%w: seq %d after %d", ErrBodyGap, ch.Seq, expectedSeq+kernel.Seq(i))
		}
		if len(ch.Data) > MaxChunkBytes {
			return nil, fmt.Errorf("%w: chunk %d bytes", ErrBodyTooLarge, len(ch.Data))
		}
		if ch.End != nil && i != len(chunks)-1 {
			return nil, fmt.Errorf("%w: end before last chunk", ErrInvalid)
		}
		if total+int64(len(ch.Data)) > MaxBodyBytes {
			end := Failed(FailureTruncated)
			out = append(out, BodyChunk{Seq: ch.Seq, End: &end})
			break
		}
		total += int64(len(ch.Data))
		out = append(out, ch)
	}
	c.bodyBytes, c.bodyHead = total, out[len(out)-1].Seq
	c.bodyEnded = out[len(out)-1].End != nil
	return out, nil
}

// Fold returns the outcome a body ended with; ok is false while it is open.
func Fold(chunks []BodyChunk) (Outcome, bool) {
	if n := len(chunks); n > 0 && chunks[n-1].End != nil {
		return *chunks[n-1].End, true
	}
	return Outcome{}, false
}

// DaemonSeq maps a log seq to the daemon's seq for the same chunk.
func DaemonSeq(base, logSeq kernel.Seq) kernel.Seq { return base + logSeq }

// LogSeq maps a daemon seq to its log seq; ok is false for chunks at or
// before base, which were delivered from memory.
func LogSeq(base, daemonSeq kernel.Seq) (kernel.Seq, bool) {
	if daemonSeq <= base {
		return 0, false
	}
	return daemonSeq - base, true
}
