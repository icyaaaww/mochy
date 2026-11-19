package stream

import "context"

// settle moves a from=round plan's ShowFrom back to where the old round
// began: right after the previous round's commit, which closed every stream
// the round opened (the loop's closeStream), so the tool results and
// other events after it show. It re-encodes the gen's chunks before the
// round mark silently and takes the last chunk that left the encoder with
// nothing open, else the GenStart. A stream still open at the mark, or a
// read that fails or ends early, keeps the plan as it was; the stream
// itself then reports a failure.
func settle(ctx context.Context, p Plan, follow Follow) Plan {
	if p.roundMark == 0 {
		return p
	}
	e := &encoder{silent: true}
	settled := p.genStart
	for it, err := range follow(ctx, p.Cursor) {
		if err != nil || it.Chunk == nil {
			return p
		}
		c := *it.Chunk
		if c.Seq >= p.roundMark {
			if !e.busy() {
				p.ShowFrom, p.ResumeOffset = settled+1, settled
			}
			return p
		}
		busy := e.busy()
		if e.chunk(c, noID) != nil {
			return p
		}
		if busy && !e.busy() {
			settled = c.Seq
		}
	}
	return p
}

// busy reports whether the old client sees a stream of the round open.
func (e *encoder) busy() bool {
	return e.text || e.reasoning != "" || len(e.calls) > 0
}
