package data

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// The stored formats are this package's own, decoupled from the domain
// field names. Kinds are stored by their String form.
type (
	outcomeV1 struct {
		Kind      string     `json:"kind"`
		Retryable bool       `json:"retryable,omitempty"`
		Class     string     `json:"class,omitempty"`
		Next      *time.Time `json:"next,omitempty"`
	}
	attemptRecordV1 struct {
		No        int64     `json:"no"`
		LeaseGen  int64     `json:"lease_gen"`
		Holder    string    `json:"holder"`
		StartedAt time.Time `json:"started_at"`
		EndedAt   time.Time `json:"ended_at"`
		Outcome   outcomeV1 `json:"outcome"`
	}
)

const attemptRecordType = "attempt_ended"

var outcomeKinds = map[string]domain.OutcomeKind{}

func init() {
	for k := domain.OutcomeSucceeded; k <= domain.OutcomeTimedOut; k++ {
		outcomeKinds[k.String()] = k
	}
}

func outcomeOf(o domain.Outcome) outcomeV1 {
	return outcomeV1{Kind: o.Kind.String(), Retryable: o.Retryable, Class: o.Class, Next: o.Next}
}

func (c outcomeV1) outcome() (domain.Outcome, error) {
	k, ok := outcomeKinds[c.Kind]
	if !ok {
		return domain.Outcome{}, fmt.Errorf("work: stored outcome kind %q", c.Kind)
	}
	return domain.Outcome{Kind: k, Retryable: c.Retryable, Class: c.Class, Next: c.Next}, nil
}

// appendRecord appends r to the item's unfenced attempt log: the record of
// attempt 1 creates the stream.
func (s *Store) appendRecord(tx store.Tx, id domain.ItemID, r domain.AttemptRecord) error {
	data, err := json.Marshal(attemptRecordV1{
		No: int64(r.No), LeaseGen: r.LeaseGen, Holder: string(r.Holder),
		StartedAt: r.StartedAt, EndedAt: r.EndedAt, Outcome: outcomeOf(r.Outcome),
	})
	if err != nil {
		return err
	}
	evs := []store.Event{{Type: attemptRecordType, Ver: 1, Data: data}}
	if r.ExpectedSeq() == 0 {
		_, err = s.db.Logs().Create(tx, attemptTable, string(id), "", evs)
		return err
	}
	return s.db.Logs().Append(tx, attemptTable, []store.AppendItem{{Key: string(id), ExpectedSeq: r.ExpectedSeq(), Events: evs}})[0].Err
}

// readRecords folds the attempt log of id; an item never started has none.
func (s *Store) readRecords(h store.Snapshot, id domain.ItemID) ([]domain.AttemptRecord, error) {
	var recs []domain.AttemptRecord
	for rec, err := range s.db.Logs().Range(h, attemptTable, string(id), 0, 0) {
		if err != nil {
			return nil, err
		}
		if rec.Type != attemptRecordType || rec.Ver != 1 {
			return nil, fmt.Errorf("work: attempt record %s/%d: unknown %s v%d", id, rec.Seq, rec.Type, rec.Ver)
		}
		var v attemptRecordV1
		if err := json.Unmarshal(rec.Data, &v); err != nil {
			return nil, fmt.Errorf("work: attempt record %s/%d: %w", id, rec.Seq, err)
		}
		out, err := v.Outcome.outcome()
		if err != nil {
			return nil, err
		}
		recs = append(recs, domain.AttemptRecord{
			No: domain.AttemptNo(v.No), LeaseGen: v.LeaseGen, Holder: domain.HolderID(v.Holder),
			StartedAt: v.StartedAt, EndedAt: v.EndedAt, Outcome: out,
		})
	}
	log, err := domain.FoldAttemptLog(id, recs)
	if err != nil {
		return nil, err
	}
	return log.Records(), nil
}
