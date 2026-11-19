package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ErrUnknownFact is a stored fact whose type or version this build cannot
// read.
var ErrUnknownFact = errors.New("inbox: unknown fact")

// Fact is the published language of inbox; payloads are stored as JSON.
type Fact interface {
	FactType() string
	FactVersion() int
}

const (
	TypeItemQueued     = "inbox.item_queued"
	TypeItemWithdrawn  = "inbox.item_withdrawn"
	TypeItemsClaimed   = "inbox.items_claimed"
	TypeQuestionAsked  = "inbox.question_asked"
	currentFactVersion = 1
)

type ItemQueuedV1 struct {
	Item   domain.ItemID   `json:"item"`
	Owner  kernel.OwnerID  `json:"owner"`
	Branch kernel.BranchID `json:"branch"`
	Kind   domain.ItemKind `json:"kind"`
	Mode   domain.Mode     `json:"mode"`
	Seq    domain.Seq      `json:"seq"`
}

type ItemWithdrawnV1 struct {
	Item   domain.ItemID   `json:"item"`
	Owner  kernel.OwnerID  `json:"owner"`
	Branch kernel.BranchID `json:"branch"`
}

// ItemsClaimedV1 lets activity lower the queued count (D-inbox-17).
type ItemsClaimedV1 struct {
	Branch kernel.BranchID `json:"branch"`
	Run    kernel.RunID    `json:"run"`
	Items  []domain.ItemID `json:"items"`
}

type QuestionAskedV1 struct {
	Question   domain.QuestionID   `json:"question"`
	Owner      kernel.OwnerID      `json:"owner"`
	Branch     kernel.BranchID     `json:"branch"`
	RootBranch kernel.BranchID     `json:"root_branch"`
	Run        kernel.RunID        `json:"run"`
	RootRun    kernel.RunID        `json:"root_run"`
	Kind       domain.QuestionKind `json:"kind"`
	Subject    string              `json:"subject,omitempty"`
	Deadline   time.Time           `json:"deadline"`
}

func (ItemQueuedV1) FactType() string    { return TypeItemQueued }
func (ItemWithdrawnV1) FactType() string { return TypeItemWithdrawn }
func (ItemsClaimedV1) FactType() string  { return TypeItemsClaimed }
func (QuestionAskedV1) FactType() string { return TypeQuestionAsked }
func (ItemQueuedV1) FactVersion() int    { return 1 }
func (ItemWithdrawnV1) FactVersion() int { return 1 }
func (ItemsClaimedV1) FactVersion() int  { return 1 }
func (QuestionAskedV1) FactVersion() int { return 1 }

// DecodeFact reads a stored payload of a known type and version. A row
// written before the kind column reads as Kind=Question with an empty
// Subject.
func DecodeFact(typ string, version int, data []byte) (Fact, error) {
	if version != currentFactVersion {
		return nil, fmt.Errorf("%w: %s v%d", ErrUnknownFact, typ, version)
	}
	switch typ {
	case TypeItemQueued:
		return decode[ItemQueuedV1](data)
	case TypeItemWithdrawn:
		return decode[ItemWithdrawnV1](data)
	case TypeItemsClaimed:
		return decode[ItemsClaimedV1](data)
	case TypeQuestionAsked:
		f, err := decode[QuestionAskedV1](data)
		if err == nil && f.Kind == "" {
			f.Kind = domain.KindQuestion
		}
		return f, err
	}
	return nil, fmt.Errorf("%w: %s v%d", ErrUnknownFact, typ, version)
}

func decode[F Fact](data []byte) (F, error) {
	var f F
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("inbox: decode %s: %w", f.FactType(), err)
	}
	return f, nil
}
