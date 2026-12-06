package app

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
)

var (
	// ErrNotStream: MonitorOutput reads a stream monitor's output only.
	ErrNotStream = errors.New("monitor: not a stream monitor")
	// ErrReleased: the ended stream's output was let go.
	ErrReleased = errors.New("monitor: output released")
	// ErrReadTooSmall: the read's bound cannot hold the character at its
	// start.
	ErrReadTooSmall = errors.New("monitor: read too small for one character")
)

// OutputRead is one read of a stream's output: Text holds bytes From to
// To. Rotated counts the bytes asked for that were rotated away first, so
// From is that much later than asked.
type OutputRead struct {
	Text     string
	From, To int64
	Rotated  int64
}

// Output reads at most max bytes of the output of the stream monitor id
// of owner, from from. Any of the owner's conversations may read it: its
// id is random and shows only in the owner's own notices and lists. It
// answers at the end of the output after domain.OutputWait, with what
// there is, rather than waiting for more; a stream that has not started
// its command yet has none. A monitor that is not the owner's, or none,
// is store.ErrNotFound; an offline machine is an error matching
// execenv.ErrOffline; a world that is gone is envapp.ErrTargetGone. An
// ended stream's output is let go at its close, at the latest a day after
// its end, and sooner when its item went Dead: then it is ErrReleased.
func (s *Service) Output(ctx context.Context, owner kernel.OwnerID, id domain.ID, from int64, max int) (OutputRead, error) {
	m, err := s.get(ctx, id)
	switch {
	case err != nil:
		return OutputRead{}, err
	case m.Owner != owner:
		return OutputRead{}, store.ErrNotFound
	case m.Source() != domain.SourceStream:
		return OutputRead{}, ErrNotStream
	case m.Closed || !m.Active() && !s.now().Before(m.ReleaseAt()):
		return OutputRead{}, ErrReleased
	}
	w, err := s.d.Targets.OpenTarget(ctx, m.Branch, target(m))
	if err != nil {
		return OutputRead{}, err
	}
	rctx, cancel := kernel.ClockTimeout(ctx, s.d.Clock, domain.OutputWait)
	defer cancel()
	key, p := domain.StreamKey(m.ID), w.Process()
	ch, err := p.Read(rctx, key, from, max)
	switch {
	case err == nil && ch.Exit != nil && ch.Exit.Aborted:
		// A fence: the record was released and killed again.
		return OutputRead{}, ErrReleased
	case err == nil:
	case ctx.Err() != nil:
		return OutputRead{}, context.Cause(ctx)
	case errors.Is(err, execenv.ErrNotFound) && m.Active():
		// Not started yet: no output so far.
		return OutputRead{From: from, To: from}, nil
	case errors.Is(err, execenv.ErrNotFound):
		return OutputRead{}, ErrReleased
	case errors.Is(err, execenv.ErrOffline):
		return OutputRead{}, err
	case rctx.Err() != nil:
		// Nothing past from yet: the end of the output so far.
		return OutputRead{From: from, To: from}, nil
	default:
		return OutputRead{}, err
	}
	start := ch.Next - int64(len(ch.Data))
	data, err := whole(rctx, p, key, ch, max)
	if err != nil {
		return OutputRead{}, err
	}
	return OutputRead{Text: string(data), From: start, To: start + int64(len(data)), Rotated: start - from}, nil
}

// whole is ch's data without a character cut short at its end, which the
// next read from To starts with. At the end of sealed output nothing more
// comes, so what is there is all of it. A read that is all the start of
// one character reads on past the end of its segment, within max, for
// the rest of it; when max cannot hold it, that is ErrReadTooSmall, and
// when no more comes in time, or it was rotated away meanwhile, the bytes
// go as they are.
func whole(ctx context.Context, p execenv.Process, key execenv.StartKey, ch execenv.Chunk, max int) ([]byte, error) {
	data, next, sealed := ch.Data, ch.Next, ch.Exit != nil
	for !sealed {
		if n := wholeLen(data); n > 0 || len(data) == 0 {
			return data[:n], nil
		}
		if len(data) >= max {
			return nil, ErrReadTooSmall
		}
		more, err := p.Read(ctx, key, next, max-len(data))
		switch {
		case err == nil && more.Next-int64(len(more.Data)) == next:
			data, next, sealed = append(data, more.Data...), more.Next, more.Exit != nil
		case err == nil || ctx.Err() != nil:
			return data, nil
		default:
			return nil, err
		}
	}
	return data, nil
}

// wholeLen is the length of data without an incomplete character at its
// end.
func wholeLen(data []byte) int {
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return i
			}
			break
		}
	}
	return len(data)
}
