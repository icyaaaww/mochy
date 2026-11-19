package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// streamLog is the fenced stream of one execution in execution_stream.
type streamLog struct{ u *unit }

func (l streamLog) Create(_ context.Context, id kernel.ExecID, fenceKey string) error {
	if _, err := l.u.s.db.Logs().Create(l.u.tx, streamTable, string(id), fenceKey, nil); err != nil {
		return err
	}
	return l.u.hint(app.StreamTopic(id))
}

// Head folds what a writer continues from: the latest GenStart, Round and
// Seal, and the last chunk. Those are read in one statement with the index
// on (key, type, seq), so their number does not grow with the rounds of the
// run. The read runs after the head's, so on PG it may also see control
// chunks committed since; they fold in as before. A control chunk at the
// head comes twice.
func (l streamLog) Head(_ context.Context, id kernel.ExecID) (domain.StreamHead, error) {
	head, _, err := l.u.s.db.Logs().Head(l.u.tx, streamTable, string(id))
	if err != nil {
		return domain.StreamHead{}, mapErr(err)
	}
	cs, err := l.query(`SELECT seq, type, ver, data, at FROM execution_stream WHERE key = ? AND (
			seq = (SELECT MAX(seq) FROM execution_stream WHERE key = ? AND type = ?) OR
			seq = (SELECT MAX(seq) FROM execution_stream WHERE key = ? AND type = ?) OR
			seq = (SELECT MAX(seq) FROM execution_stream WHERE key = ? AND type = ?))
		UNION ALL SELECT seq, type, ver, data, at FROM execution_stream WHERE key = ? AND seq = ?
		ORDER BY seq`,
		string(id), string(id), string(domain.ChunkGenStart), string(id), string(domain.ChunkRound),
		string(id), string(domain.ChunkSeal), string(id), int64(head))
	if err != nil {
		return domain.StreamHead{}, err
	}
	return foldChunks(cs, id, int64(head))
}

// PlanHead folds every control chunk and the last chunk: a reader planning
// from an old cursor needs each Round mark to know which round a seq is in.
// Its read cost may grow with the run, so a writer's continuation does not
// use it.
func (l streamLog) PlanHead(_ context.Context, id kernel.ExecID) (domain.StreamHead, error) {
	head, _, err := l.u.s.db.Logs().Head(l.u.tx, streamTable, string(id))
	if err != nil {
		return domain.StreamHead{}, mapErr(err)
	}
	cs, err := l.query(`SELECT seq, type, ver, data, at FROM execution_stream WHERE key = ? AND type <> ?
		UNION ALL SELECT seq, type, ver, data, at FROM execution_stream WHERE key = ? AND seq = ?
		ORDER BY seq`, string(id), string(domain.ChunkData), string(id), int64(head))
	if err != nil {
		return domain.StreamHead{}, err
	}
	return foldChunks(cs, id, int64(head))
}

// foldChunks folds the control chunks among cs and the chunk at head.
func foldChunks(cs []domain.Chunk, id kernel.ExecID, head int64) (domain.StreamHead, error) {
	var control []domain.Chunk
	var tail *domain.Chunk
	for i := range cs {
		c := cs[i]
		if c.Seq == head && tail == nil {
			tail = &cs[i]
		}
		if c.Control() && (len(control) == 0 || control[len(control)-1].Seq != c.Seq) {
			control = append(control, c)
		}
	}
	if head != 0 && tail == nil {
		return domain.StreamHead{}, fmt.Errorf("%w: stream %s has no chunk at head %d", errCodec, id, head)
	}
	return domain.Fold(control, tail), nil
}

func (l streamLog) query(sql string, args ...any) ([]domain.Chunk, error) {
	rows, err := query.Of(l.u.tx).Query(sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Chunk
	for rows.Next() {
		var r store.Record
		if err := rows.Scan(&r.Seq, &r.Type, &r.Ver, &r.Data, &r.At); err != nil {
			return nil, err
		}
		c, err := decodeChunk(r)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (l streamLog) ReadRange(_ context.Context, id kernel.ExecID, from int64, limit int) ([]domain.Chunk, error) {
	if from < 1 || limit <= 0 {
		return nil, nil
	}
	var out []domain.Chunk
	for r, err := range l.u.s.db.Logs().Range(l.u.tx, streamTable, string(id), kernel.Seq(from-1), kernel.Seq(from-1+int64(limit))) {
		if err != nil {
			return nil, mapErr(err)
		}
		c, err := decodeChunk(r)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Append is the fenced append: lease joins the Tx's fence set (in memory
// when the Tx declared it), then the stream's FenceKey is judged by it. A
// committed Seal also drops the stream from this process's batcher.
func (l streamLog) Append(_ context.Context, id kernel.ExecID, expectedSeq int64, lease kernel.LeaseRef, cs []domain.Chunk) error {
	if err := checkSeqs(id, expectedSeq, cs); err != nil {
		return err
	}
	logs := l.u.s.db.Logs()
	if err := l.u.s.db.Leases().Check(l.u.tx, lease); err != nil {
		return fenceErr(lostVerdict(l.u.tx, logs, streamTable, string(id), lease, err))
	}
	if err := logs.Append(l.u.tx, streamTable, []store.AppendItem{{Key: string(id), ExpectedSeq: kernel.Seq(expectedSeq), Events: eventsOf(cs)}})[0].Err; err != nil {
		return fenceErr(err)
	}
	if n := len(cs); n > 0 && cs[n-1].Kind == domain.ChunkSeal {
		l.u.tx.OnCommit(func() { l.u.s.batch.Forget(id) })
	}
	return l.u.hint(app.StreamTopic(id))
}

// lostVerdict names why lease failed its Check before an append to key, as
// the per-append fence did: a missing stream, then a stream of another
// fence key (ErrFenceMismatch), else the Check's own error. It reads the
// head only on this failure path.
func lostVerdict(tx store.Tx, logs store.Logs, table, key string, lease kernel.LeaseRef, checked error) error {
	_, fk, err := logs.Head(tx, table, key)
	switch {
	case err != nil:
		return err
	case fk != lease.Key:
		return fmt.Errorf("%w: stream fenced by %q, ref of %q", store.ErrFenceMismatch, fk, lease.Key)
	}
	return checked
}

// fenceErr names a store fence mismatch with the domain's error too, so
// callers match either.
func fenceErr(err error) error {
	switch {
	case errors.Is(err, store.ErrFenceMismatch):
		return fmt.Errorf("%w: %w", domain.ErrFenceMismatch, err)
	case errors.Is(err, store.ErrNotFound):
		return mapErr(err)
	}
	return err
}
