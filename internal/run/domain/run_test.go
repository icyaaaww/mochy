package domain

import (
	"errors"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func admitReq(kind RunKind) AdmitRequest {
	return AdmitRequest{Owner: "o1", Target: ExistingBranch("b1"), AdmitKey: "k1",
		RequestHash: []byte("h1"), Kind: kind, Config: ConfigSnapshot{Mode: agentdomain.ModeAgent, FgWindow: time.Minute}}
}

var place = Placement{Exec: "r1", Tree: "t1", Branch: "b1"}

func admitted(t *testing.T) *Record {
	t.Helper()
	r, err := Admit(admitReq(KindUser), place, nil, convdomain.BranchStatus{Tree: "t1"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return &r
}

// ended is r with its root ended with o.
func ended(r *Record, o execdomain.Outcome) *Record {
	c := *r
	c.State, c.Outcome = execdomain.StateEnded, o
	return &c
}

func TestAdmit(t *testing.T) {
	busy := admitted(t)
	stopping := *busy
	stopping.State = execdomain.StateStopping
	tests := []struct {
		name   string
		req    AdmitRequest
		active *Record
		branch convdomain.BranchStatus
		want   error
	}{
		{"idle branch", admitReq(KindUser), nil, convdomain.BranchStatus{Tree: "t1"}, nil},
		{"ended active is idle", admitReq(KindUser), ended(busy, Completed()), convdomain.BranchStatus{}, nil},
		{"delivered active is idle", admitReq(KindUser), &Record{State: execdomain.StateDelivered}, convdomain.BranchStatus{}, nil},
		{"busy", admitReq(KindUser), busy, convdomain.BranchStatus{}, ErrSlotBusy},
		{"stopping still holds the slot", admitReq(KindUser), &stopping, convdomain.BranchStatus{}, ErrSlotBusy},
		{"deleted wins over busy", admitReq(KindUser), busy, convdomain.BranchStatus{Deleted: true}, wire.ErrBranchDeleted},
		{"delegated without parent", admitReq(KindDelegated), nil, convdomain.BranchStatus{}, ErrInvalidRun},
		{"no mode", AdmitRequest{Owner: "o1", AdmitKey: "k", Kind: KindUser}, nil, convdomain.BranchStatus{}, ErrInvalidRun},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Admit(tt.req, place, tt.active, tt.branch, t0)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if err != nil {
				return
			}
			if r.ID != "r1" || r.Exec() != "r1" || r.State != execdomain.StateLive || r.Ended() ||
				r.Lineage.Root != "r1" || r.Lineage.RootBranch != "b1" || r.Config.Mode != agentdomain.ModeAgent {
				t.Fatalf("run = %+v", r)
			}
		})
	}
}

func TestChildLineage(t *testing.T) {
	parent := admitted(t)
	req := admitReq(KindDelegated)
	req.Lineage = ChildLineage(*parent)
	child, err := Admit(req, Placement{Exec: "x2", Tree: "t1", Branch: "b2"}, nil, convdomain.BranchStatus{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if child.ID != "x2" || child.Lineage.Root != "r1" || *child.Lineage.Parent != "r1" || child.Lineage.RootBranch != "b1" {
		t.Fatalf("child = %+v", child)
	}
}

func TestMatchAdmitKey(t *testing.T) {
	r := admitted(t)
	other := admitReq(KindUser)
	other.RequestHash = []byte("h2")
	dualReq := admitReq(KindUser)
	dualReq.RequestHash, dualReq.SentHash = []byte("blob-a"), []byte("sent-a")
	dualRec, err := Admit(dualReq, place, nil, convdomain.BranchStatus{Tree: "t1"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	legacyBlob := &Record{ID: "r-old", RequestHash: []byte("blob-a")}
	flakyRetry := admitReq(KindUser)
	flakyRetry.RequestHash, flakyRetry.SentHash = []byte("inline-a"), []byte("sent-a")
	rollbackRetry := admitReq(KindUser)
	rollbackRetry.RequestHash = []byte("blob-a")
	otherDual := admitReq(KindUser)
	otherDual.RequestHash, otherDual.SentHash = []byte("blob-b"), []byte("sent-b")
	tests := []struct {
		name     string
		existing *Record
		req      AdmitRequest
		want     *Record
		err      error
	}{
		{"none", nil, admitReq(KindUser), nil, nil},
		{"same hash replays", r, admitReq(KindUser), r, nil},
		{"different hash", r, other, nil, ErrIdempotencyConflict},
		{"legacy stored matches dual retry", legacyBlob, dualReq, legacyBlob, nil},
		{"dual stored matches rollback single hash", &dualRec, rollbackRetry, &dualRec, nil},
		{"dual stored matches flaky retry by sent hash", &dualRec, flakyRetry, &dualRec, nil},
		{"dual stored rejects different image", &dualRec, otherDual, nil, ErrIdempotencyConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MatchAdmitKey(tt.existing, tt.req)
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}
