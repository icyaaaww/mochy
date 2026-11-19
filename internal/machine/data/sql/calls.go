package sql

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
)

const callCols = `id, machine_id, route, op_kind, op_payload, caller_key, caller_gen, sealed, deadline,
	state, dispatch_epoch, dispatch_process, dispatched, base_offset, base_set,
	body_head, body_bytes, body_ended, outcome, ended_at, durable, version`

func callArgs(c *domain.Call) ([]any, error) {
	s := c.Snapshot()
	out, err := jsonText(outcomeOf(s.Outcome))
	if err != nil {
		return nil, err
	}
	// dispatch_process is no longer read. The previous release still reads
	// it after a rollback, so the column stays until a later release drops
	// it with machine_holders.
	return []any{string(s.ID), string(s.Machine), int64(s.Route), string(s.Op.Kind), s.Op.Payload,
		s.Caller.Key, s.Caller.Gen, []byte(s.Sealed), s.Deadline, int64(s.State), int64(s.DispatchEpoch),
		"", s.Dispatched, int64(s.BaseOffset), s.BaseSet, int64(s.BodyHead),
		s.BodyBytes, s.BodyEnded, out, nullTime(s.EndedAt), s.Durable}, nil
}

func scanCall(r scanner) (*domain.Call, int64, error) {
	var (
		id, machine, kind, callerKey, dispProc, outcome string
		route, callerGen, state, dispEpoch, base, head  int64
		bodyBytes, ver                                  int64
		payload, sealed                                 []byte
		deadline                                        time.Time
		endedAt                                         *time.Time
		dispatched, baseSet, bodyEnded, durable         bool
	)
	if err := r.Scan(&id, &machine, &route, &kind, &payload, &callerKey, &callerGen, &sealed, &deadline,
		&state, &dispEpoch, &dispProc, &dispatched, &base, &baseSet, &head, &bodyBytes, &bodyEnded,
		&outcome, &endedAt, &durable, &ver); err != nil {
		return nil, 0, mapErr(err)
	}
	var oc outcomeCol
	if err := json.Unmarshal([]byte(outcome), &oc); err != nil {
		return nil, 0, err
	}
	return domain.RestoreCall(domain.CallSnapshot{
		ID: domain.CallID(id), Machine: kernel.MachineID(machine), Route: domain.RouteKind(route),
		Op:     domain.Op{Kind: domain.OpKind(kind), Payload: payload},
		Caller: kernel.LeaseRef{Key: callerKey, Gen: callerGen}, Sealed: sealed, Deadline: deadline,
		State: domain.CallState(state), DispatchEpoch: domain.Epoch(dispEpoch),
		Dispatched: dispatched, BaseOffset: kernel.Seq(base), BaseSet: baseSet, BodyHead: kernel.Seq(head),
		BodyBytes: bodyBytes, BodyEnded: bodyEnded, Outcome: oc.outcome(), EndedAt: timeOf(endedAt), Durable: durable,
	}), ver, nil
}

// Body chunks are log events of type "chunk", version 1.
const (
	chunkType = "chunk"
	chunkVer  = 1
)

type chunkRec struct {
	Data []byte      `json:"data,omitempty"`
	End  *outcomeCol `json:"end,omitempty"`
}

func chunkEvents(chunks []domain.BodyChunk) ([]store.Event, error) {
	evs := make([]store.Event, len(chunks))
	for i, ch := range chunks {
		rec := chunkRec{Data: ch.Data}
		if ch.End != nil {
			oc := outcomeOf(*ch.End)
			rec.End = &oc
		}
		b, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		evs[i] = store.Event{Type: chunkType, Ver: chunkVer, Data: b}
	}
	return evs, nil
}

func chunkOf(r store.Record) (domain.BodyChunk, error) {
	if r.Type != chunkType || r.Ver != chunkVer {
		return domain.BodyChunk{}, fmt.Errorf("machine: body event %s v%d", r.Type, r.Ver)
	}
	var rec chunkRec
	if err := json.Unmarshal(r.Data, &rec); err != nil {
		return domain.BodyChunk{}, err
	}
	ch := domain.BodyChunk{Seq: r.Seq, Data: rec.Data}
	if rec.End != nil {
		o := rec.End.outcome()
		ch.End = &o
	}
	return ch, nil
}
